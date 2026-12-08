package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxSteps = 12
const maxToolResultChars = 20_000

type Engine struct {
	Store    *Store
	Repo     *RepoProvider
	Model    ModelProvider
	Artifact *ArtifactStore
	Events   func(runID, event string, payload any)
}

func NewEngine(store *Store, repo *RepoProvider, model ModelProvider, artifacts *ArtifactStore) *Engine {
	return &Engine{Store: store, Repo: repo, Model: model, Artifact: artifacts}
}

func (e *Engine) emit(runID, event string, payload any) {
	if e.Events != nil {
		e.Events(runID, event, payload)
	}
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

	for steps < maxSteps {
		if ctx.Err() != nil {
			break
		}
		steps++
		e.emit(run.ID, "progress", map[string]any{"step": steps, "attempt": 1})
		remaining := maxSteps - steps
		turnMsgs := msgs
		if remaining <= 3 {
			turnMsgs = append(append([]ChatMessage{}, msgs...), ChatMessage{Role: "system",
				Content: fmt.Sprintf("[Turn budget] %d step(s) left. Stop exploring. Use the evidence already returned and give the final answer now, citing exact file paths and line numbers. If evidence is insufficient, state that explicitly.", remaining)})
		}
		req := ChatRequest{Messages: turnMsgs, Tools: toolSpecs}
		if remaining <= 1 {
			req.Tools = nil // force a final answer
		}
		resp, err := e.Model.Chat(ctx, req)
		if err != nil {
			_ = e.Store.FailRun(run.ID, sessionID, err.Error())
			return run, "", err
		}
		tokens += resp.Tokens
		if len(resp.ToolCalls) == 0 {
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
				out, callErr = e.doRead(ctx, run, call, msgs, &usedEvidence, ctxBuilder)
			default:
				callErr = "unknown tool"
			}
			if callErr != "" {
				out = `{"error":"` + callErr + `"}`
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
	if err := e.Store.AppendAssistant(run.ID, sessionID, answer, steps, tokens, refusal); err != nil {
		return run, answer, err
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
	used *[]Evidence, ctxBuilder *Context) (string, string) {
	var a readArgs
	if err := json.Unmarshal([]byte(call.Function.Arguments), &a); err != nil {
		return "", "invalid arguments"
	}
	if a.Path == "" {
		return "", "path required"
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
	note := "Only this bounded window is returned; use line_start to request another window."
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
