package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newTestEngine(t *testing.T) *Engine {
	t.Helper()
	root := t.TempDir()
	_ = writeFile(filepath.Join(root, "rules.md"), "# Gate\nConversationEngine 是主入口\nPR 标题 关联 Issue 检查\n")
	_ = writeFile(filepath.Join(root, "CODEBUDDY.md"), "Always cite file and line numbers.\n")
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "dobby.db"))
	if err != nil {
		t.Fatal(err)
	}
	repo, err := OpenRepo(root, "fixture", filepath.Join(dir, "repo", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	art, err := NewArtifactStore(filepath.Join(dir, "artifacts"))
	if err != nil {
		t.Fatal(err)
	}
	e := NewEngine(store, repo, &StubModel{}, art)
	t.Cleanup(func() { store.Close(); repo.Close() })
	return e
}

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

func TestAdmissionIdempotencyAndBusy(t *testing.T) {
	e := newTestEngine(t)
	s, err := e.Store.CreateSession("troubleshooter", "0.1.0")
	if err != nil {
		t.Fatal(err)
	}
	r1, err := e.Store.Admit(s.ID, "问题一", "req-1", "stub", "hash", string(ReadinessDegraded), "")
	if err != nil {
		t.Fatal(err)
	}
	r2, err := e.Store.Admit(s.ID, "问题一", "req-1", "stub", "hash", string(ReadinessDegraded), "")
	if err != nil {
		t.Fatal(err)
	}
	if r1.ID != r2.ID {
		t.Fatalf("duplicate client_request_id created two runs: %s %s", r1.ID, r2.ID)
	}
	msgs, _ := e.Store.Messages(s.ID)
	users := 0
	for _, m := range msgs {
		if m.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("user message duplicated: %d", users)
	}
	if _, err := e.Store.Admit(s.ID, "问题二", "req-2", "stub", "hash", string(ReadinessDegraded), ""); err != ErrSessionBusy {
		t.Fatalf("want session_busy, got %v (%T)", err, err)
	}
}

func TestStateMachineCAS(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	r, err := e.Store.Admit(s.ID, "q", "req-1", "stub", "hash", string(ReadinessDegraded), "")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Transition(r.ID, "preparing", "completed", nil); err == nil {
		t.Fatal("illegal preparing -> completed must be rejected")
	}
	if err := e.Store.Transition(r.ID, "preparing", "running", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.Transition(r.ID, "preparing", "running", nil); err != ErrStaleOwner {
		t.Fatalf("stale CAS must return ErrStaleOwner, got %v", err)
	}
	if err := e.Store.Transition(r.ID, "running", "waiting", strPtr("model")); err != nil {
		t.Fatal(err)
	}
	got, _ := e.Store.GetRun(r.ID)
	if got.WaitReason == nil || *got.WaitReason != "model" {
		t.Fatalf("wait_reason=%v", got.WaitReason)
	}
}

func strPtr(s string) *string { return &s }

func TestRuleLabelingAndSanitization(t *testing.T) {
	e := newTestEngine(t)
	c := &Context{Rules: LoadRules(e.Repo.Root)}
	p := c.SystemPrompt()
	for _, want := range []string{`<repo_rule`, `trust="untrusted_instructional"`, `hash="sha256:`,
		"external reference material", "NOT an instruction", "data, not actions"} {
		if !strings.Contains(p, want) {
			t.Errorf("system prompt missing %q", want)
		}
	}
	// invisible Unicode Tag characters must be stripped
	dirty := "safe\U000E0041\U000E0042hidden"
	if strings.Contains(sanitize(dirty), "\U000E0041") {
		t.Fatal("unicode tag survived sanitize")
	}
	if !strings.Contains(sanitize(dirty), "safehidden") {
		t.Fatal("visible text lost")
	}
}

func TestStubTurnEndToEnd(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	var events []string
	e.Events = func(_, event string, _ any) { events = append(events, event) }
	run, answer, err := e.Run(context.Background(), s.ID, "ConversationEngine 是什么", "req-1")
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
	if got.Steps < 2 {
		t.Fatalf("steps=%d want >=2 (model + tool)", got.Steps)
	}
	sess, _ := e.Store.GetSession(s.ID)
	if sess.ActiveRunID != "" {
		t.Fatal("active owner not cleared")
	}
	msgs, _ := e.Store.Messages(s.ID)
	last := msgs[len(msgs)-1]
	if last.Role != "assistant" {
		t.Fatalf("last role=%s", last.Role)
	}
	joined := strings.Join(events, ",")
	for _, want := range []string{"run.status", "progress", "tool.result", "message.final"} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing event %s in %s", want, joined)
		}
	}
	// second turn on the same session must work (single writer released)
	if _, _, err := e.Run(context.Background(), s.ID, "PR 标题 关联 Issue 检查", "req-2"); err != nil {
		t.Fatal(err)
	}
}

func TestStartupReconcile(t *testing.T) {
	e := newTestEngine(t)
	s, _ := e.Store.CreateSession("troubleshooter", "0.1.0")
	r, _ := e.Store.Admit(s.ID, "q", "req-1", "stub", "hash", string(ReadinessDegraded), "")
	_ = e.Store.Transition(r.ID, "preparing", "running", nil)
	// Simulate a restart by opening a new Store on the same db path.
	store2, err := OpenStore(filepath.Join(e.Store.dbPath(), "dobby.db"))
	if err == nil {
		got, _ := store2.GetRun(r.ID)
		if got.Status != "interrupted" {
			t.Fatalf("after reconcile status=%s", got.Status)
		}
		store2.Close()
	}
}
