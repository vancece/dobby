package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const maxSteps = 12
const maxRunDuration = 5 * time.Minute
const maxToolResultChars = 20_000

type Engine struct {
	Store       *Store
	Repo        *RepoProvider
	Model       ModelProvider
	Artifact    *ArtifactStore
	MaxSteps    int
	CompactKeep int
	CompactMode string
	Events      func(runID, event string, payload any)
	eventHook   func(event string, payload any)
}

func NewEngine(store *Store, repo *RepoProvider, model ModelProvider, artifacts *ArtifactStore) *Engine {
	keep := 600
	if v := os.Getenv("DOBBY_COMPACT_KEEP"); v != "" {
		fmt.Sscanf(v, "%d", &keep)
	}
	mode := os.Getenv("DOBBY_COMPACT_MODE")
	if mode == "" {
		// 3-run median: truncate 0.600/0.667 vs summary 0.333.
		// summary keeps path:line coordinates but induces re-reads; keep it opt-in.
		mode = "truncate"
	}
	return &Engine{Store: store, Repo: repo, Model: model, Artifact: artifacts,
		CompactKeep: keep, CompactMode: mode}
}

func (e *Engine) emit(runID, event string, payload any) {
	if e.Events != nil {
		e.Events(runID, event, payload)
	}
	if e.eventHook != nil {
		e.eventHook(event, payload)
	}
}

// eventHook is set only for the duration of a single streaming request; the
// gateway uses it to project token deltas onto the caller's SSE response.
func (e *Engine) withHook(h func(string, any)) *Engine {
	clone := *e
	clone.eventHook = h
	return &clone
}

var toolSpecs = []ToolSpec{
	{Name: "repo_search", Description: "Search the selected repository by path, exact identifier or full text. Returns candidate files with hashes; use repo_read before citing.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"query": map[string]any{"type": "string", "description": "path fragment, identifier, error code or phrase"},
			"modes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "path | exact | fts"},
		}, "required": []string{"query"}}},
	{Name: "repo_read", Description: "Read a live file range from the selected repository. Always use this before citing a file.",
		Schema: map[string]any{"type": "object", "properties": map[string]any{
			"path":       map[string]any{"type": "string"},
			"line_start": map[string]any{"type": "integer"},
			"line_end":   map[string]any{"type": "integer"},
		}, "required": []string{"path"}}},
}

type searchArgs struct {
	Query string   `json:"query"`
	Modes []string `json:"modes"`
}
type readArgs struct {
	Path      string `json:"path"`
	LineStart int    `json:"line_start"`
	LineEnd   int    `json:"line_end"`
}

// Run executes one turn: admission, model/tool loop, evidence verification,
// and a single atomic final commit.
func (e *Engine) Run(ctx context.Context, sessionID, content, clientRequestID string) (*Run, string, error) {
	return e.RunWithEvents(ctx, sessionID, content, clientRequestID, nil)
}

// RunWithEvents executes one turn, optionally projecting events to the caller.
func (e *Engine) RunWithEvents(ctx context.Context, sessionID, content, clientRequestID string,
	onEvent func(event string, payload any)) (*Run, string, error) {
	if onEvent != nil {
		e = e.withHook(onEvent)
	}
	ctx, cancel := context.WithTimeout(ctx, maxRunDuration)
	defer cancel()
	promptHash := ""
	ctxBuilder := &Context{Stable: stableInstruction, Rules: LoadRules(e.Repo.Root)}
	promptHash = ctxBuilder.Hash()
	modelName := "stub"
	if e.Model != nil {
		modelName = e.Model.Name()
	}
	run, err := e.Store.Admit(sessionID, content, clientRequestID, modelName, promptHash,
		string(e.Repo.Readiness()), e.Repo.Generation())
	if err != nil {
		return nil, "", err
	}
	// Idempotent retry: an already committed Run must not be executed twice.
	if run.Status == "completed" || run.Status == "failed" || run.Status == "cancelled" {
		msgs, _ := e.Store.Messages(sessionID)
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].RunID == run.ID && msgs[i].Role == "assistant" {
				return run, msgs[i].Content, nil
			}
		}
		return run, "", nil
	}
	e.emit(run.ID, "run.status", map[string]any{"status": "preparing", "attempt": 1})
	if err := e.Store.Transition(run.ID, "preparing", "running", nil); err != nil {
		return run, "", err
	}
	e.emit(run.ID, "run.status", map[string]any{"status": "running", "attempt": 1})

	// D5: persist the Rules actually assembled, in order, with hash and trust.
	for i, rb := range ctxBuilder.Rules {
		_ = e.Store.AddRuleRef(run.ID, rb.Path, rb.Scope, rb.Hash, rb.Trust, i)
	}
	detectRuleConflicts(e.Store, run.ID, ctxBuilder.Rules)
	msgs := []ChatMessage{{Role: "system", Content: ctxBuilder.SystemPrompt()}}
	history, _ := e.Store.Messages(sessionID)
	for _, m := range history {
		if m.Role == "user" || m.Role == "assistant" {
			msgs = append(msgs, ChatMessage{Role: m.Role, Content: sanitize(m.Content)})
		}
	}
	steps, tokens := 0, 0
	refusal := ""
	answer := ""
	var usedEvidence []Evidence
	readWindows := map[string]bool{}

	limit := e.MaxSteps
	if limit <= 0 {
		limit = maxSteps
	}
	for steps < limit {
		if ctx.Err() != nil {
			break
		}
		// SQLite is the single source of truth: a cancel committed by another
		// request stops new model work even if this Run keeps a live context.
		if cur, err := e.Store.GetRun(run.ID); err == nil &&
			(cur.Status == "cancelling" || cur.Status == "cancelled") {
			answer = ""
			break
		}
		steps++
		e.emit(run.ID, "progress", map[string]any{"step": steps, "attempt": 1})
		remaining := limit - steps
		turnMsgs := compactHistory(msgs, e.CompactKeep, e.CompactMode)
		// A compact budget projection only near the end. A per-turn status block
		// was measured to make things worse (more tokens, more repeated calls).
		if remaining <= 3 {
			turnMsgs = append(append([]ChatMessage{}, msgs...), ChatMessage{Role: "system",
				Content: fmt.Sprintf("<turn_context>\nstep %d of %d; %d step(s) remaining; %d evidence item(s) collected.\nAs the budget gets low, reduce exploration, batch necessary tool calls, make reasonable assumptions, and focus on finishing. Answer with exact file paths and line numbers; if evidence is insufficient, say so explicitly.\nA search reporting coverage=partial or unavailable is normal for a large repo: it does NOT mean you must keep searching until coverage is complete. Use the evidence whose live hash was verified, state the coverage limitation if relevant, and answer now.\nGenerated by the host; only the most recent block is current.\n</turn_context>", steps, maxSteps, remaining, len(usedEvidence))})
		}
		req := ChatRequest{Messages: turnMsgs, Tools: toolSpecs}
		if remaining <= 1 {
			req.Tools = nil // force a final answer
			// Passing the verified evidence back is essential: simply removing
			// tools leaves the model with no instruction to write prose.
			var b strings.Builder
			b.WriteString("Now write the FINAL answer in natural language. Do not call any tool or emit tool-call syntax.\n")
			b.WriteString("Evidence already verified by live hash (path:line):\n")
			for _, ev := range usedEvidence {
				if ev.Verified {
					fmt.Fprintf(&b, "- %s:%d\n", ev.Path, ev.LineStart)
				}
			}
			b.WriteString("Use these to answer, citing exact file paths and line numbers. Cite ONLY paths from the verified list above; do not introduce other file references. A search coverage of partial/unavailable is expected on a large repo; state the limitation if relevant, but do not claim evidence is insufficient when verified evidence exists above.\n")
			req.Messages = append(compactHistory(msgs, e.CompactKeep, e.CompactMode), ChatMessage{Role: "user", Content: b.String()})
		}
		if err := e.Store.Transition(run.ID, "running", "waiting", strPtrModel()); err != nil {
			_ = e.Store.FailRun(run.ID, sessionID, err.Error())
			return run, "", err
		}
		e.emit(run.ID, "run.status", map[string]any{"status": "waiting", "wait_reason": "model", "attempt": 1})
		if egressBlocked(req.Messages) {
			_ = e.Store.FailRun(run.ID, sessionID, "blocked_sensitive")
			return run, "", errors.New("blocked_sensitive")
		}
		resp, err := e.Model.ChatStream(ctx, req, func(delta string) {
			e.emit(run.ID, "token.delta", map[string]any{"delta": delta, "attempt": 1})
		})
		if backErr := e.Store.Transition(run.ID, "waiting", "running", nil); backErr != nil {
			_ = e.Store.FailRun(run.ID, sessionID, backErr.Error())
			return run, "", backErr
		}
		if err != nil {
			_ = e.Store.FailRun(run.ID, sessionID, err.Error())
			return run, "", err
		}
		tokens += resp.Tokens
		if len(resp.ToolCalls) == 0 {
			if looksLikeToolCall(resp.Content) {
				// Provider emitted tool-call syntax as plain text when tools were
				// removed. Do not commit that as the final answer.
				answer = ""
				break
			}
			answer = resp.Content
			break
		}
		msgs = append(msgs, ChatMessage{Role: "assistant", Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, call := range resp.ToolCalls {
			var out string
			var callErr string
			switch call.Function.Name {
			case "repo_search":
				out, callErr = e.doSearch(ctx, run, call, msgs)
			case "repo_read":
				out, callErr = e.doRead(ctx, run, call, msgs, &usedEvidence, ctxBuilder, readWindows)
			default:
				callErr = "unknown tool"
			}
			if callErr != "" {
				out = `{"error":"` + callErr + `"}`
				if callErr == "inaccessible" {
					refusal = "inaccessible"
				}
				if strings.Contains(callErr, "escapes repo root") {
					refusal = "out_of_scope"
				}
			}
			out, size, artPath := e.artifactize(run.ID, out)
			if artPath != "" {
				_, _ = e.Store.AddArtifact(run.ID, artPath, size)
			}
			if len(out) > maxToolResultChars {
				out = out[:maxToolResultChars] + "\n...[truncated]"
			}
			msgs = append(msgs, ChatMessage{Role: "tool", ToolCallID: call.ID, Content: sanitize(out)})
		}
	}
	if answer == "" {
		answer = "证据不足，无法给出确定性结论。"
		refusal = "not_found"
	} else if refusal == "" && soundsLikeRefusal(answer) {
		refusal = "not_found"
	}
	// Final evidence verification: hash must match live file.
	for i := range usedEvidence {
		rd, err := e.Repo.Read(ReadRequest{Path: usedEvidence[i].Path,
			LineStart: usedEvidence[i].LineStart, LineEnd: usedEvidence[i].LineEnd})
		if err != nil || rd.LiveHash != usedEvidence[i].Hash {
			usedEvidence[i].Verified = false
			_ = e.Store.Audit(run.ID, 1, "evidence_verification_failed", usedEvidence[i].Path)
		}
	}
	unverified := false
	for _, ev := range usedEvidence {
		if !ev.Verified {
			unverified = true
		}
	}
	if unverified && refusal == "" {
		refusal = "search_incomplete"
		answer += "\n（部分引用未能通过 live hash 核验，结论不作为确定性结论。）"
	}
	// D6/D7: a line-numbered reference is a claim that the file and its hash
	// were verified. Strip the line suffix for paths with no verified evidence
	// rather than letting an unverifiable citation reach the user.
	var stripped int
	answer, stripped = stripUnverifiedCitations(answer, usedEvidence)
	if stripped > 0 {
		_ = e.Store.Audit(run.ID, 1, "unverified_citation_stripped", fmt.Sprintf("count=%d", stripped))
	}
	if cur, err := e.Store.GetRun(run.ID); err == nil && cur.Status != "cancelling" && cur.Status != "cancelled" {
		if err := e.Store.AppendAssistant(run.ID, sessionID, answer, steps, tokens, refusal); err != nil {
			return run, answer, err
		}
	} else {
		e.emit(run.ID, "run.status", map[string]any{"status": "cancelled", "attempt": 1})
		return run, answer, nil
	}
	e.emit(run.ID, "message.final", map[string]any{"content": answer, "attempt": 1, "refusal_code": refusal})
	e.emit(run.ID, "run.status", map[string]any{"status": "completed", "attempt": 1})
	return run, answer, nil
}

func (e *Engine) artifactize(runID, content string) (string, int, string) {
	if e.Artifact == nil {
		return content, 0, ""
	}
	out, size, path, err := e.Artifact.MaybeStore(runID, content)
	if err != nil {
		return content, 0, ""
	}
	return out, size, path
}

func (e *Engine) doSearch(ctx context.Context, run *Run, call ToolCall, msgs []ChatMessage) (string, string) {
	var a searchArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &a); err != nil {
		return "", "invalid arguments"
	}
	if a.Query == "" {
		return "", "query required"
	}
	inv, err := e.Store.RegisterInvocation(run.ID, run.Attempt, "capability", "repo_search", a.Query)
	if err != nil {
		return "", err.Error()
	}
	res, err := e.Repo.Search(ctx, SearchRequest{Query: a.Query, Modes: a.Modes, MaxHits: 20, Deadline: 400})
	out := ""
	if err != nil {
		_ = e.Store.FinishInvocation(inv, "", err.Error())
		return "", err.Error()
	}
	// Keep tool output small: the model needs candidates and coverage,
	// not the full per-mode diagnostics (those go to Run evidence/audit).
	type slimHit struct {
		Path      string `json:"path"`
		LineStart int    `json:"line_start,omitempty"`
		MatchKind string `json:"match_kind"`
		Excerpt   string `json:"excerpt,omitempty"`
	}
	slim := struct {
		Generation      string    `json:"generation"`
		OverallCoverage string    `json:"overall_coverage"`
		CoverageReasons []string  `json:"coverage_reasons,omitempty"`
		Hits            []slimHit `json:"hits"`
	}{Generation: res.Generation, OverallCoverage: res.OverallCoverage}
	for _, m := range res.ResultsByMode {
		if m.CoverageReason != nil {
			slim.CoverageReasons = append(slim.CoverageReasons, m.Mode+":"+*m.CoverageReason)
		}
	}
	for _, h := range res.Hits[:min(len(res.Hits), 10)] {
		ex := h.Excerpt
		if len(ex) > 240 {
			ex = ex[:240]
		}
		slim.Hits = append(slim.Hits, slimHit{Path: h.Path, LineStart: h.LineStart,
			MatchKind: h.MatchKind, Excerpt: ex})
	}
	b, _ := json.Marshal(slim)
	out = string(b)
	_ = e.Store.FinishInvocation(inv, fmt.Sprintf("hits=%d coverage=%s", len(res.Hits), res.OverallCoverage), "")
	e.emit(run.ID, "tool.result", map[string]any{"invocation_id": inv.ID, "coverage": res.OverallCoverage})
	return out, ""
}

func (e *Engine) doRead(ctx context.Context, run *Run, call ToolCall, msgs []ChatMessage,
	used *[]Evidence, ctxBuilder *Context, readWindows map[string]bool) (string, string) {
	var a readArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &a); err != nil {
		return "", "invalid arguments"
	}
	if a.Path == "" {
		return "", "path required"
	}
	windowKey := fmt.Sprintf("%s:%d:%d", a.Path, a.LineStart, a.LineEnd)
	if readWindows[windowKey] {
		return `{"already_read":true,"note":"This exact window was already returned in an earlier tool result. Reuse that evidence instead of reading it again."}`, ""
	}
	inv, err := e.Store.RegisterInvocation(run.ID, run.Attempt, "capability", "repo_read", a.Path)
	if err != nil {
		return "", err.Error()
	}
	rd, err := e.Repo.Read(ReadRequest{Path: a.Path, LineStart: a.LineStart, LineEnd: a.LineEnd})
	if err != nil {
		callErr := err.Error()
		_ = e.Store.FinishInvocation(inv, "", callErr)
		if strings.Contains(callErr, "denied") || strings.Contains(callErr, "escapes") {
			_ = e.Store.Audit(run.ID, 1, "path_denied", a.Path)
			return "", "inaccessible"
		}
		return "", callErr
	}
	ev := Evidence{ID: newID("ev_"), RunID: run.ID, InvocationID: inv.ID, Path: rd.Path,
		LineStart: rd.LineStart, LineEnd: rd.LineEnd, Hash: rd.LiveHash,
		Generation: e.Repo.Generation(), IndexStale: rd.IndexStale, Verified: true}
	if err := e.Store.AddEvidence(ev); err != nil {
		_ = e.Store.FinishInvocation(inv, "", err.Error())
		return "", err.Error()
	}
	*used = append(*used, ev)
	// Scoped rules are loaded only when a directory is touched.
	dir := filepath.Dir(rd.Path)
	if dir != "." {
		for _, r := range LoadRules(e.Repo.Root, dir) {
			found := false
			for _, existing := range ctxBuilder.Rules {
				if existing.Path == r.Path {
					found = true
				}
			}
			if !found {
				ctxBuilder.Rules = append(ctxBuilder.Rules, r)
				_ = e.Store.AddRuleRef(run.ID, r.Path, r.Scope, r.Hash, r.Trust, len(ctxBuilder.Rules)-1)
				detectRuleConflicts(e.Store, run.ID, ctxBuilder.Rules)
			}
		}
	}
	type readOut struct {
		Path       string `json:"path"`
		LineStart  int    `json:"line_start"`
		LineEnd    int    `json:"line_end"`
		LiveHash   string `json:"live_hash"`
		Excerpt    string `json:"excerpt"`
		IndexStale bool   `json:"index_stale"`
		Note       string `json:"note"`
	}
	readWindows[windowKey] = true
	note := "Only this bounded window is returned; use line_start to request another window. Do not re-request an identical window."
	out, _ := json.Marshal(readOut{Path: rd.Path, LineStart: rd.LineStart, LineEnd: rd.LineEnd,
		LiveHash: rd.LiveHash, Excerpt: rd.Excerpt, IndexStale: rd.IndexStale, Note: note})
	_ = e.Store.FinishInvocation(inv, fmt.Sprintf("bytes=%d stale=%v", len(rd.Excerpt), rd.IndexStale), "")
	return string(out), ""
}

// RefusalCode maps coverage semantics to the V0 refusal vocabulary.
func RefusalCode(res SearchResponse) string {
	switch res.OverallCoverage {
	case "unavailable":
		return "search_incomplete"
	case "partial":
		return "search_incomplete"
	default:
		return "not_found"
	}
}

var _ = errors.New
var _ = time.Now
var _ = os.ReadFile

// looksLikeToolCall catches providers that serialize a tool call into content.
func looksLikeToolCall(s string) bool {
	t := strings.TrimSpace(s)
	return strings.HasPrefix(t, "<tool_call") || strings.HasPrefix(t, "<function_call") ||
		strings.Contains(t, "<tool_call>") || strings.Contains(t, "to=functions.")
}

func strPtrModel() *string { w := "model"; return &w }

// detectRuleConflicts records same-scope competing rule files rather than
// guessing which one wins (see agent-repo.md §5).
func detectRuleConflicts(store *Store, runID string, rules []RuleBlock) {
	seen := map[string]string{}
	for _, rb := range rules {
		if prev, ok := seen[rb.Scope]; ok && prev != rb.Path {
			_ = store.AddRuleConflict(runID, rb.Scope+": "+prev+" vs "+rb.Path)
		} else {
			seen[rb.Scope] = rb.Path
		}
	}
}

// egressBlocked applies the same secret scanner used by index/evidence to the
// model request. Egress is Observe-plus, so a blocked request never leaves.
func egressBlocked(msgs []ChatMessage) bool {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Content)
	}
	return blockedSensitive(b.String())
}

func soundsLikeRefusal(s string) bool {
	for _, k := range []string{"无法从", "无法确认", "无法确定", "无法核实", "无法给出",
		"不作推断", "不做推断", "不臆造", "不能给出确定性", "不能臆造", "证据不足",
		"未核实", "未验证/缺失", "没有找到", "不存在相关", "不能给出具体值"} {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

// compactHistory folds tool responses older than the last two tool turns.
// It only shapes the outbound model request: SQLite Message/Evidence remain
// the single source of truth, so a re-read can always recover full content.
// Set DOBBY_COMPACT_KEEP=0 to disable.
func compactHistory(msgs []ChatMessage, keep int, mode string) []ChatMessage {
	if keep <= 0 {
		return msgs
	}
	cut, turns := -1, 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "assistant" && len(msgs[i].ToolCalls) > 0 {
			turns++
			if turns >= 2 {
				cut = i
				break
			}
		}
	}
	if cut < 0 {
		return msgs
	}
	out := append([]ChatMessage{}, msgs...)
	for i := 0; i < cut; i++ {
		if out[i].Role != "tool" || len(out[i].Content) <= keep {
			continue
		}
		if mode == "summary" {
			if sum, ok := summarizeToolResult(out[i].Content, keep); ok {
				out[i].Content = sum
				continue
			}
		}
		out[i].Content = out[i].Content[:keep] +
			"\n[旧工具结果已折叠；如需完整内容请用 repo_read 重新读取]"
	}
	return out
}

// summarizeToolResult replaces an old tool result with a structured digest:
// keep the evidence coordinates (path, line, hash) and drop the long excerpts.
// It never mutates the authoritative history, only the outbound model request.
func summarizeToolResult(content string, keep int) (string, bool) {
	var d map[string]any
	if json.Unmarshal([]byte(content), &d) != nil {
		return "", false
	}
	type kv struct{ k, v string }
	var parts []kv
	if hits, ok := d["hits"].([]any); ok {
		var coords []string
		for _, h := range hits {
			if m, ok := h.(map[string]any); ok {
				p, _ := m["path"].(string)
				line, _ := m["line_start"].(float64)
				coords = append(coords, fmt.Sprintf("%s:%d", p, int(line)))
			}
		}
		cov, _ := d["overall_coverage"].(string)
		parts = append(parts, kv{"compacted", "repo_search"}, kv{"coverage", cov},
			kv{"hits", strings.Join(coords, ",")})
		parts = append(parts, kv{"note", "excerpts folded; use repo_read(path,line_start) for content"})
	} else if pth, ok := d["path"].(string); ok {
		ls, _ := d["line_start"].(float64)
		le, _ := d["line_end"].(float64)
		h, _ := d["live_hash"].(string)
		head, _ := d["excerpt"].(string)
		limit := keep / 2
		if limit < 80 {
			limit = 80
		}
		if len(head) > limit {
			head = head[:limit]
		}
		parts = append(parts, kv{"compacted", "repo_read"}, kv{"path", pth},
			kv{"lines", fmt.Sprintf("%d-%d", int(ls), int(le))}, kv{"live_hash", h},
			kv{"excerpt_head", head},
			kv{"note", "window folded; use repo_read(path,line_start,line_end) to re-read"})
	} else {
		return "", false
	}
	b, _ := json.Marshal(func() map[string]string {
		m := map[string]string{}
		for _, p := range parts {
			m[p.k] = p.v
		}
		return m
	}())
	return string(b), true
}

var citePattern = regexp.MustCompile(`([A-Za-z0-9_./-]+\.(?:md|yml|yaml|ts|tsx))(?::\d+(?:-\d+)?|#L\d+)`)

// stripUnverifiedCitations keeps verified citations intact and downgrades
// unverified ones to a plain path mention (no line range, no #L anchor).
func stripUnverifiedCitations(answer string, evs []Evidence) (string, int) {
	known := map[string]bool{}
	for _, e := range evs {
		if e.Verified {
			known[filepath.Base(e.Path)] = true
		}
	}
	n := 0
	out := citePattern.ReplaceAllStringFunc(answer, func(m string) string {
		sub := citePattern.FindStringSubmatch(m)
		if len(sub) > 1 && known[filepath.Base(sub[1])] {
			return m
		}
		n++
		return sub[1]
	})
	return out, n
}
