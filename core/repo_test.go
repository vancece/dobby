package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestV0RetrievalProbes runs the same probe set as eval/README.md against the
// production repo provider, so contract changes are caught by regressions.
func TestV0RetrievalProbes(t *testing.T) {
	root := os.Getenv("DOBBY_TEST_REPO")
	if root == "" || os.Getenv("DOBBY_TEST_FULL_PROBES") != "1" {
		t.Skip("set DOBBY_TEST_REPO and DOBBY_TEST_FULL_PROBES=1 to run the full probe suite; the 40k-file index is slow on pure-Go SQLite, use tools/probe for the baseline")
	}
	db := os.Getenv("DOBBY_TEST_INDEX")
	if db == "" {
		db = filepath.Join(t.TempDir(), "index.db")
	}
	r, err := OpenRepo(root, "genie", db)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Generation() == "" {
		if err := r.Index(context.Background()); err != nil {
			t.Fatal(err)
		}
		t.Logf("indexed generation %s", r.Generation())
	} else {
		t.Logf("reusing index %s at %s", r.Generation(), db)
	}
	b, err := os.ReadFile("../eval/probes/v0-retrieval.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Probes []struct {
			ID       string   `json:"id"`
			Query    string   `json:"query"`
			Mode     string   `json:"mode"`
			Expected []string `json:"expected"`
		} `json:"probes"`
	}
	if err := json.Unmarshal(b, &suite); err != nil {
		t.Fatal(err)
	}
	var recall, mrr float64
	for _, p := range suite.Probes {
		resp, err := r.Search(context.Background(), SearchRequest{
			Query: p.Query, Modes: []string{p.Mode}, MaxHits: 10,
		})
		if err != nil {
			t.Errorf("%s: %v", p.ID, err)
			continue
		}
		got := map[string]int{}
		for i, h := range resp.Hits {
			if _, ok := got[h.Path]; !ok {
				got[h.Path] = i + 1
			}
		}
		found := 0
		best := 0.0
		for _, e := range p.Expected {
			if rank, ok := got[e]; ok {
				found++
				if best == 0 || 1/float64(rank) > best {
					best = 1 / float64(rank)
				}
			}
		}
		rc := 0.0
		if len(p.Expected) > 0 {
			rc = float64(found) / float64(len(p.Expected))
		}
		recall += rc
		mrr += best
		t.Logf("%-34s %-6s recall=%.2f mrr=%.2f hits=%d", p.ID, p.Mode, rc, best, len(resp.Hits))
	}
	n := float64(len(suite.Probes))
	t.Logf("MEAN recall@10=%.3f mrr=%.3f (baseline 0.667 / 0.485)", recall/n, mrr/n)
}

func TestSearchRejectsBadInput(t *testing.T) {
	r := &RepoProvider{}
	for _, req := range []SearchRequest{
		{Query: "  "},
		{Query: "x", Modes: []string{"bogus"}},
		{Query: "x", PathPrefix: "../../etc"},
	} {
		if _, err := r.Search(context.Background(), req); err == nil {
			t.Errorf("expected rejection for %+v", req)
		}
	}
}

func TestNormalizeIdentifiers(t *testing.T) {
	got := normalizeIdentifiers("ConversationEngine repo.search check-issue-quality-gate")
	want := "conversation engine repo search check issue quality gate"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestBlockedSensitive(t *testing.T) {
	if !blockedSensitive("token sk-abcdefghijklmnopqrstuvwxyz1234") {
		t.Fatal("expected secret to be blocked")
	}
	if blockedSensitive("ordinary documentation text") {
		t.Fatal("ordinary text should pass")
	}
}

func TestRepoProviderContract(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"rules.md":        "# Gate\nPR 标题 关联 Issue 检查\nConversationEngine 是主入口\n",
		"docs/design.md":  "# Design\ncheck-issue-quality-gate 校验脚本\n",
		"pkg/src/tool.go": "package src\n// ToolSearch noiseRate\n",
	}
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("SECRET=abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := OpenRepo(root, "fixture", filepath.Join(root, "data", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := r.Index(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != "repo-index:1" {
		t.Fatalf("generation=%s", r.Generation())
	}

	// path mode
	resp, err := r.Search(context.Background(), SearchRequest{Query: "rules.md", Modes: []string{"path"}})
	if err != nil || len(resp.Hits) != 1 || resp.Hits[0].Path != "rules.md" {
		t.Fatalf("path search: %v %+v", err, resp.Hits)
	}
	// exact mode with camelCase identifier (normalized auxiliary column)
	resp, err = r.Search(context.Background(), SearchRequest{Query: "ConversationEngine", Modes: []string{"exact"}})
	if err != nil || len(resp.Hits) != 1 || resp.Hits[0].Path != "rules.md" {
		t.Fatalf("exact search: %v %+v", err, resp.Hits)
	}
	if resp.Hits[0].LineStart != 3 {
		t.Fatalf("line_start=%d want 3", resp.Hits[0].LineStart)
	}
	if !strings.Contains(resp.Hits[0].Excerpt, "ConversationEngine") {
		t.Fatal("excerpt missing literal")
	}
	// CJK whole sentence: unicode61 keeps one token, phrase path must still work
	resp, err = r.Search(context.Background(), SearchRequest{Query: "PR 标题 关联 Issue 检查", Modes: []string{"exact"}})
	if err != nil || len(resp.Hits) != 1 {
		t.Fatalf("CJK exact: %v %+v", err, resp.Hits)
	}
	// stable merge priority: exact before path before fts
	resp, err = r.Search(context.Background(), SearchRequest{Query: "rules.md", Modes: []string{"fts", "path", "exact"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) > 0 && resp.Hits[0].MatchKind != "path" && resp.Hits[0].MatchKind != "exact" {
		t.Fatalf("unexpected first match_kind %s", resp.Hits[0].MatchKind)
	}
	// live read with hash consistency
	rd, err := r.Read(ReadRequest{Path: "rules.md", LineStart: 1, LineEnd: 3})
	if err != nil || rd.IndexStale || rd.LiveHash == "" {
		t.Fatalf("read: %v %+v", err, rd)
	}
	// path escape and deny layers
	for _, bad := range []string{"../outside.md", "/etc/passwd", ".env"} {
		if _, err := r.Read(ReadRequest{Path: bad}); err == nil {
			t.Errorf("expected rejection for %s", bad)
		}
	}
	// .env must never enter the index
	resp, err = r.Search(context.Background(), SearchRequest{Query: "SECRET", Modes: []string{"exact", "fts"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range resp.Hits {
		if h.Path == ".env" {
			t.Fatal(".env entered index")
		}
	}
	// incremental re-index keeps the same hash and advances generation
	if err := r.Index(context.Background()); err != nil {
		t.Fatal(err)
	}
	if r.Generation() != "repo-index:2" {
		t.Fatalf("generation=%s", r.Generation())
	}
}

func TestDegradedFirstAndCoverage(t *testing.T) {
	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "rules.md"), []byte("# Gate\nConversationEngine 是主入口\n"), 0o644)
	_ = os.MkdirAll(filepath.Join(root, "docs"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "docs", "design.md"), []byte("check-issue-quality-gate 校验脚本\n"), 0o644)
	r, err := OpenRepo(root, "fixture", filepath.Join(root, "data", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	// Opening never builds an index and is immediately usable.
	if r.Readiness() != ReadinessDegraded {
		t.Fatalf("readiness=%s want ready_degraded", r.Readiness())
	}
	if r.Generation() != "" {
		t.Fatalf("generation=%s want empty", r.Generation())
	}
	resp, err := r.Search(context.Background(), SearchRequest{
		Query: "ConversationEngine", Modes: []string{"exact", "path", "fts"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.Hits) == 0 || resp.Hits[0].Path != "rules.md" {
		t.Fatalf("degraded search failed: %+v", resp.Hits)
	}
	if resp.OverallCoverage == "complete" {
		t.Fatal("fts unavailable must not be reported as complete overall")
	}
	var ftsRes *ModeResult
	for i := range resp.ResultsByMode {
		if resp.ResultsByMode[i].Mode == "fts" {
			ftsRes = &resp.ResultsByMode[i]
		}
	}
	if ftsRes == nil || ftsRes.Coverage != "unavailable" || ftsRes.CoverageReason == nil || *ftsRes.CoverageReason != "not_indexed" {
		t.Fatalf("fts result wrong: %+v", ftsRes)
	}
	for _, res := range resp.ResultsByMode {
		if res.Mode == "exact" && res.Backend != "live_scan" {
			t.Fatalf("exact backend=%s", res.Backend)
		}
	}

	// A live read works with no index at all.
	rd, err := r.Read(ReadRequest{Path: "rules.md"})
	if err != nil || !strings.Contains(rd.Excerpt, "ConversationEngine") {
		t.Fatalf("read: %v %+v", err, rd)
	}

	// Background build promotes readiness without blocking earlier work.
	r.IndexAsync()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && r.Readiness() != ReadinessIndexed {
		time.Sleep(10 * time.Millisecond)
	}
	if r.Readiness() != ReadinessIndexed {
		t.Fatalf("readiness=%s err=%s", r.Readiness(), r.LastBuildError())
	}
	resp2, err := r.Search(context.Background(), SearchRequest{Query: "ConversationEngine", Modes: []string{"fts"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp2.ResultsByMode) != 1 || resp2.ResultsByMode[0].Coverage == "unavailable" {
		t.Fatalf("indexed fts wrong: %+v", resp2.ResultsByMode)
	}
}

func TestSearchCoverageNeverFakesNotFound(t *testing.T) {
	root := t.TempDir()
	for i := 0; i < 12; i++ {
		_ = os.WriteFile(filepath.Join(root, fmt.Sprintf("f%02d.md", i)), []byte("ordinary text\n"), 0o644)
	}
	r, err := OpenRepo(root, "fixture", filepath.Join(root, "data", "index.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	resp, err := r.Search(context.Background(), SearchRequest{
		Query: "no_such_identifier", Modes: []string{"exact"}, Deadline: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	res := resp.ResultsByMode[0]
	if len(res.Hits) == 0 && res.Coverage == "complete" && res.DeadlineHit {
		t.Fatal("complete coverage with deadline_hit must not be trusted as not_found")
	}
	if resp.OverallCoverage == "unavailable" && res.Coverage == "partial" {
		t.Fatal("partial mode must keep overall at partial")
	}
}
