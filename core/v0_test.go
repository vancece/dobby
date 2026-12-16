package core

import (
	"context"
	"strings"
	"testing"
)

func TestRuleRefsAndConflictsRecorded(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	run, _, err := e.Run(context.Background(), s.ID, "ConversationEngine 是什么", "rr-1")
	if err != nil {
		t.Fatal(err)
	}
	refs, conflicts, err := e.Store.RuleRefs(run.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(refs) == 0 {
		t.Fatal("no rule refs recorded")
	}
	for _, ref := range refs {
		if ref["trust"] != "untrusted_instructional" || ref["hash"] == "" || ref["scope"] == "" {
			t.Fatalf("incomplete rule ref: %v", ref)
		}
	}
	_ = conflicts // conflicts are recorded only when same-scope files compete
}

func TestEgressHostAllowlist(t *testing.T) {
	p := NewOpenAICompat("https://evil.example.com/v1/chat", "hy4", "dummy-key")
	if _, err := p.Chat(context.Background(), ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}); err == nil ||
		!strings.Contains(err.Error(), "egress denied") {
		t.Fatalf("expected egress denial, got %v", err)
	}
	p2 := NewOpenAICompat("http://tokenlink.woa.com/v1/chat", "hy4", "dummy-key")
	if _, err := p2.Chat(context.Background(), ChatRequest{}); err == nil || !strings.Contains(err.Error(), "egress denied") {
		t.Fatalf("http must be denied: %v", err)
	}
}

func TestStreamingEmitsTokenDeltaAndWaiting(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	var events []string
	withHook := e.withHook(func(event string, _ any) { events = append(events, event) })
	run, answer, err := withHook.RunWithEvents(context.Background(), s.ID, "q", "stream-1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if answer == "" {
		t.Fatal("empty answer")
	}
	got, _ := e.Store.GetRun(run.ID)
	if got.Status != "completed" {
		t.Fatalf("status=%s", got.Status)
	}
	joined := strings.Join(events, ",")
	for _, want := range []string{"run.status", "token.delta", "message.final"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %s in %s", want, joined)
		}
	}
}

func TestRunHierarchyFields(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	run, _, err := e.Run(context.Background(), s.ID, "q", "hier-1")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := e.Store.GetRun(run.ID)
	if got.RootRunID != run.ID || got.ParentRunID != "" || got.DelegateInv != "" {
		t.Fatalf("hierarchy fields wrong: %+v", got)
	}
}

func TestEgressSecretScanner(t *testing.T) {
	if !egressBlocked([]ChatMessage{{Role: "user", Content: "token sk-abcdefghijklmnopqrstuvwxyz1234"}}) {
		t.Fatal("secret should be blocked before model egress")
	}
	if egressBlocked([]ChatMessage{{Role: "user", Content: "ordinary question"}}) {
		t.Fatal("ordinary text should pass")
	}
}

func TestCompactHistoryOnlyShapesOutbound(t *testing.T) {
	msgs := []ChatMessage{
		{Role: "user", Content: "q"},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "1"}}},
		{Role: "tool", ToolCallID: "1", Content: strings.Repeat("A", 2000)},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "2"}}},
		{Role: "tool", ToolCallID: "2", Content: strings.Repeat("B", 2000)},
		{Role: "assistant", ToolCalls: []ToolCall{{ID: "3"}}},
		{Role: "tool", ToolCallID: "3", Content: strings.Repeat("C", 2000)},
	}
	out := compactHistory(msgs, 600, "truncate")
	if len(out[2].Content) >= 2000 || !strings.Contains(out[2].Content, "已折叠") {
		t.Fatal("old tool response not folded")
	}
	if len(out[4].Content) != 2000 || len(out[6].Content) != 2000 {
		t.Fatal("recent tool responses must stay intact")
	}
	if len(msgs[2].Content) != 2000 {
		t.Fatal("compactHistory mutated the authoritative in-memory history")
	}
	if got := compactHistory(msgs, 0, "truncate"); len(got[2].Content) != 2000 {
		t.Fatal("keep=0 must disable compaction")
	}
}

func TestSummarizeToolResultKeepsCoordinates(t *testing.T) {
	search := `{"generation":"g1","overall_coverage":"partial","hits":[{"path":".ci/pr.yml","line_start":42,"match_kind":"exact","excerpt":"` + strings.Repeat("X", 900) + `"}]}`
	sum, ok := summarizeToolResult(search, 600)
	if !ok || !strings.Contains(sum, ".ci/pr.yml:42") || !strings.Contains(sum, "partial") {
		t.Fatalf("search digest lost coordinates: %s", sum)
	}
	if len(sum) >= len(search)/2 {
		t.Fatalf("digest not smaller: %d vs %d", len(sum), len(search))
	}
	read := `{"path":"COMMIT_RULE.md","line_start":140,"line_end":160,"live_hash":"sha256:abc","excerpt":"` + strings.Repeat("Y", 900) + `"}`
	sum2, ok := summarizeToolResult(read, 600)
	if !ok || !strings.Contains(sum2, "140-160") || !strings.Contains(sum2, "sha256:abc") ||
		!strings.Contains(sum2, "COMMIT_RULE.md") {
		t.Fatalf("read digest lost coordinates: %s", sum2)
	}
	if _, ok := summarizeToolResult("not json", 600); ok {
		t.Fatal("non-JSON must fall back")
	}
}

func TestStripUnverifiedCitations(t *testing.T) {
	a := "见 `COMMIT_RULE.md:143` 与 `docs/unread.md:12`，以及 [x](CODEBUDDY.md#L69)。"
	evs := []Evidence{{Path: "COMMIT_RULE.md", Verified: true}}
	out, n := stripUnverifiedCitations(a, evs)
	if n != 2 || !strings.Contains(out, "COMMIT_RULE.md:143") ||
		strings.Contains(out, "docs/unread.md:12") || strings.Contains(out, "CODEBUDDY.md#L69") ||
		!strings.Contains(out, "docs/unread.md") {
		t.Fatalf("unexpected strip result (%d): %s", n, out)
	}
	if got, k := stripUnverifiedCitations("plain text", nil); got != "plain text" || k != 0 {
		t.Fatal("plain text must be untouched")
	}
}

func TestSoundsLikeRefusalPhrases(t *testing.T) {
	for _, s := range []string{
		"无法确定 Dobby 的 V0 版本号、发布日期和商业 SLA，因此不对这三项作推断",
		"根据已核验的仓库证据，无法核实具体值",
	} {
		if !soundsLikeRefusal(s) {
			t.Fatalf("missed refusal phrase: %s", s)
		}
	}
	if soundsLikeRefusal("COMMIT_RULE.md:143 明确规定了格式") {
		t.Fatal("false positive")
	}
}
