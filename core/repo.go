// Package core holds the V0 minimal runtime. Files stay flat until they grow.
package core

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// Readiness mirrors docs/agent-retrieval.md §2.
type Readiness string

const (
	ReadinessLoading  Readiness = "loading"
	ReadinessDegraded Readiness = "ready_degraded"
	ReadinessIndexed  Readiness = "ready_indexed"
	ReadinessDraining Readiness = "draining"
	ReadinessFailed   Readiness = "failed"
)

type SearchRequest struct {
	Query         string   `json:"query"`
	Modes         []string `json:"modes"`
	PathPrefix    string   `json:"path_prefix,omitempty"`
	MaxHits       int      `json:"max_hits,omitempty"`
	Generation    string   `json:"index_generation,omitempty"`
	MinScoreRatio float64  `json:"min_score_ratio,omitempty"`
	Deadline      int      `json:"deadline_ms,omitempty"`
}

type Hit struct {
	SourceURI   string  `json:"source_uri"`
	Path        string  `json:"path"`
	LineStart   int     `json:"line_start"`
	LineEnd     int     `json:"line_end"`
	IndexedHash string  `json:"indexed_hash"`
	MatchKind   string  `json:"match_kind"`
	Score       float64 `json:"score"`
	Excerpt     string  `json:"excerpt"`
}

// ModeResult reports coverage per requested mode so a partial index can never
// be presented as "no matches". See docs/agent-retrieval.md §4.
type ModeResult struct {
	Mode           string   `json:"mode"`
	Backend        string   `json:"backend"`
	Coverage       string   `json:"coverage"`
	CoverageReason *string  `json:"coverage_reason"`
	UncoveredScope []string `json:"uncovered_scope"`
	Generation     *string  `json:"generation"`
	Stale          bool     `json:"stale"`
	ScannedFiles   int      `json:"scanned_files"`
	CandidateFiles int      `json:"candidate_files"`
	LimitHit       bool     `json:"limit_hit"`
	DeadlineHit    bool     `json:"deadline_hit"`
	Hits           []Hit    `json:"hits"`
}

type SearchResponse struct {
	Generation      string       `json:"generation"`
	Hits            []Hit        `json:"hits"`
	RequestedModes  []string     `json:"requested_modes"`
	OverallCoverage string       `json:"overall_coverage"`
	ResultsByMode   []ModeResult `json:"results_by_mode"`
}

type ReadRequest struct {
	Path       string `json:"path"`
	LineStart  int    `json:"line_start,omitempty"`
	LineEnd    int    `json:"line_end,omitempty"`
	Generation string `json:"index_generation,omitempty"`
}

type ReadResponse struct {
	Path       string `json:"path"`
	LineStart  int    `json:"line_start"`
	LineEnd    int    `json:"line_end"`
	LiveHash   string `json:"live_hash"`
	Excerpt    string `json:"excerpt"`
	IndexStale bool   `json:"index_stale"`
}

// RepoProvider owns its index store and the live fallback scan.
type RepoProvider struct {
	Root               string
	Name               string
	db                 *sql.DB
	mu                 sync.RWMutex
	readiness          Readiness
	generation         string
	lastError          string
	buildOnce          sync.Once
	maxIndexFiles      int
	indexBudgetHit     bool
	indexTotalFiles    int
	indexSelectedFiles int
	pathCache          []string
	pathCacheOnce      sync.Once
}

var defaultDeny = []string{
	".git", "node_modules", "bazel-bin", "bazel-out", "bazel-genie", "bazel-testlogs",
	"vendor", "dist", "build", "data", "eval", "tests", ".workbuddy", ".idea", ".vscode",
}

var textExt = map[string]bool{
	".md": true, ".yml": true, ".yaml": true, ".go": true, ".ts": true, ".tsx": true,
	".js": true, ".mjs": true, ".json": true, ".txt": true, ".sh": true,
}

var sensitivePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9_]{20,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{20,}\b`),
}

const (
	maxFileBytes      = 512 * 1024
	defaultScanFiles  = 20000
	maxScanCandidates = 20000
	defaultDeadlineMs = 2000
	defaultIndexFiles = 6000
)

// OpenRepo validates root and policy, then immediately enters ready_degraded.
// Building the FTS index is never a prerequisite for the first answer.
func OpenRepo(root, name, indexPath string) (*RepoProvider, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("repo root is not a directory: %s", abs)
	}
	if err := os.MkdirAll(filepath.Dir(indexPath), 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(filepath.Dir(indexPath), 0o700)
	db, err := sql.Open("sqlite", indexPath)
	if err != nil {
		return nil, err
	}
	if err := migrateRepo(db); err != nil {
		db.Close()
		return nil, err
	}
	r := &RepoProvider{Root: abs, Name: name, db: db, readiness: ReadinessDegraded}
	var g string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key='generation'`).Scan(&g); err == nil && g != "" {
		r.generation = g
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM fts_content`).Scan(&n); err == nil && n > 0 {
			r.readiness = ReadinessIndexed
			for k, dst := range map[string]*int{"index_total_files": &r.indexTotalFiles, "index_selected_files": &r.indexSelectedFiles} {
				var v string
				if db.QueryRow(`SELECT value FROM meta WHERE key=?`, k).Scan(&v) == nil {
					fmt.Sscanf(v, "%d", dst)
				}
			}
			var bh string
			if db.QueryRow(`SELECT value FROM meta WHERE key='index_budget_hit'`).Scan(&bh) == nil {
				r.indexBudgetHit = bh == "true"
			}
		}
	}
	return r, nil
}

func migrateRepo(db *sql.DB) error {
	for _, s := range []string{
		`CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE IF NOT EXISTS files(path TEXT PRIMARY KEY, content_hash TEXT, byte_size INTEGER, generation TEXT, source_class TEXT)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS fts_content USING fts5(path, raw_text, normalized_identifiers, tokenize='unicode61')`,
	} {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (r *RepoProvider) Close() error { return r.db.Close() }
func (r *RepoProvider) Readiness() Readiness {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.readiness
}
func (r *RepoProvider) Generation() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.generation
}
func (r *RepoProvider) LastBuildError() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.lastError
}

// IndexAsync starts a background FTS build. It never blocks Search or Read.
func (r *RepoProvider) IndexAsync() {
	r.buildOnce.Do(func() {
		go func() {
			if err := r.Index(context.Background()); err != nil {
				r.mu.Lock()
				r.lastError = err.Error()
				// A failed build must not mark an already validated root as failed.
				r.mu.Unlock()
			}
		}()
	})
}

// Index performs an incremental content-hash build over a value-ordered,
// bounded set of files. A large repository never blocks the first answer and
// the uncovered part is reported honestly through coverage metadata.
func (r *RepoProvider) Index(ctx context.Context) error {
	r.mu.RLock()
	cur := r.generation
	budget := r.maxIndexFiles
	r.mu.RUnlock()
	if budget <= 0 {
		budget = defaultIndexFiles
	}
	next := "repo-index:1"
	if cur != "" {
		var n int
		fmt.Sscanf(cur, "repo-index:%d", &n)
		next = fmt.Sprintf("repo-index:%d", n+1)
	}
	existing := map[string]string{}
	rows, err := r.db.Query(`SELECT path, content_hash FROM files`)
	if err == nil {
		for rows.Next() {
			var p, h string
			_ = rows.Scan(&p, &h)
			existing[p] = h
		}
		rows.Close()
	}
	type cand struct {
		path string
		prio int
	}
	var cands []cand
	err = filepath.Walk(r.Root, func(p string, info os.FileInfo, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil || info == nil {
			return nil
		}
		rel, err := filepath.Rel(r.Root, p)
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if rel != "." && denied(rel) {
				return filepath.SkipDir
			}
			return nil
		}
		if info.Size() > maxFileBytes || info.Size() == 0 {
			return nil
		}
		if denied(rel) || !textExt[strings.ToLower(filepath.Ext(rel))] {
			return nil
		}
		cands = append(cands, cand{rel, priority(rel)})
		return nil
	})
	if err != nil {
		return err
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].prio != cands[j].prio {
			return cands[i].prio < cands[j].prio
		}
		return cands[i].path < cands[j].path
	})
	budgetHit := len(cands) > budget
	selected := cands
	if budgetHit {
		selected = cands[:budget]
	}

	seen := map[string]bool{}
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	written := 0
	for _, c := range selected {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		b, err := os.ReadFile(filepath.Join(r.Root, c.path))
		if err != nil || blockedSensitive(string(b)) {
			continue
		}
		seen[c.path] = true
		sum := sha256.Sum256(b)
		hash := "sha256:" + hex.EncodeToString(sum[:8])
		if existing[c.path] == hash {
			continue
		}
		if err := upsertFileTx(tx, c.path, hash, len(b), next, string(b)); err != nil {
			return err
		}
		written++
	}
	for p := range existing {
		if !seen[p] {
			if _, err := tx.Exec(`DELETE FROM fts_content WHERE path=?`, p); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM files WHERE path=?`, p); err != nil {
				return err
			}
		}
	}
	for k, v := range map[string]string{
		"generation": next, "index_total_files": fmt.Sprint(len(cands)),
		"index_selected_files": fmt.Sprint(len(selected)),
		"index_budget_hit":     fmt.Sprint(budgetHit),
		"index_written_files":  fmt.Sprint(written),
	} {
		if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, k, v); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.mu.Lock()
	r.generation = next
	r.readiness = ReadinessIndexed
	r.lastError = ""
	r.indexBudgetHit = budgetHit
	r.indexTotalFiles, r.indexSelectedFiles = len(cands), len(selected)
	r.mu.Unlock()
	return nil
}

// IndexStats reports the bounded-index scope for coverage reporting.
func (r *RepoProvider) IndexStats() (total, selected int, budgetHit bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.indexTotalFiles, r.indexSelectedFiles, r.indexBudgetHit
}

func upsertFileTx(tx *sql.Tx, rel, hash string, size int, gen, content string) error {
	if _, err := tx.Exec(`DELETE FROM fts_content WHERE path=?`, rel); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO fts_content(path,raw_text,normalized_identifiers) VALUES(?,?,?)`,
		rel, content, normalizeIdentifiers(content)); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO files(path,content_hash,byte_size,generation,source_class) VALUES(?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET content_hash=excluded.content_hash, byte_size=excluded.byte_size, generation=excluded.generation`,
		rel, hash, size, gen, classify(rel))
	return err
}

func denied(rel string) bool {
	for _, d := range defaultDeny {
		if rel == d || strings.HasPrefix(rel, d+"/") || strings.Contains(rel, "/"+d+"/") {
			return true
		}
	}
	base := filepath.Base(rel)
	return strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")
}

func blockedSensitive(s string) bool {
	for _, p := range sensitivePatterns {
		if p.MatchString(s) {
			return true
		}
	}
	return false
}

func classify(rel string) string {
	base := filepath.Base(rel)
	if base == "CODEBUDDY.md" || base == "AGENTS.md" || strings.Contains(rel, ".codebuddy/rules/") {
		return "rule"
	}
	if strings.HasPrefix(rel, "docs/") {
		return "doc"
	}
	return "source"
}

// priority mirrors the "index by value" order in agent-retrieval.md §5.
func priority(rel string) int {
	base := strings.ToLower(filepath.Base(rel))
	switch {
	case base == "codebuddy.md" || base == "agents.md" || strings.Contains(rel, ".codebuddy/rules/"):
		return 0
	case base == "commit_rule.md" || strings.HasPrefix(rel, ".ci/") ||
		strings.Contains(rel, "/scripts/check-") || strings.HasPrefix(rel, "policy/") ||
		strings.HasSuffix(base, ".schema.json"):
		return 1 // CI gates, commit rules and SPI contracts are high-value evidence
	case strings.HasPrefix(base, "readme") || base == "architecture.md" || strings.Contains(base, "troubleshoot"):
		return 2
	case strings.HasPrefix(rel, "docs/"):
		return 3
	default:
		return 4
	}
}

var identSep = regexp.MustCompile(`[^A-Za-z0-9]+`)

func normalizeIdentifiers(s string) string {
	var out []string
	for _, tok := range identSep.Split(s, -1) {
		if tok == "" {
			continue
		}
		for _, part := range splitCamel(tok) {
			out = append(out, strings.ToLower(part))
		}
	}
	return strings.Join(out, " ")
}

func splitCamel(s string) []string {
	var parts []string
	runes := []rune(s)
	start := 0
	for i := 1; i < len(runes); i++ {
		prev, cur := runes[i-1], runes[i]
		if (unicode.IsLower(prev) && unicode.IsUpper(cur)) ||
			(i+1 < len(runes) && unicode.IsUpper(prev) && unicode.IsUpper(cur) && unicode.IsLower(runes[i+1])) {
			parts = append(parts, string(runes[start:i]))
			start = i
		}
	}
	return append(parts, string(runes[start:]))
}

var modeRank = map[string]int{"exact": 0, "path": 1, "fts": 2}

func reason(s string) *string { return &s }

func (r *RepoProvider) Search(ctx context.Context, req SearchRequest) (SearchResponse, error) {
	if strings.TrimSpace(req.Query) == "" {
		return SearchResponse{}, errors.New("empty query")
	}
	if len(req.Modes) == 0 {
		req.Modes = []string{"path", "exact", "fts"}
	}
	for _, m := range req.Modes {
		if _, ok := modeRank[m]; !ok {
			return SearchResponse{}, fmt.Errorf("unknown mode %q", m)
		}
	}
	if req.MaxHits <= 0 {
		req.MaxHits = 20
	}
	if req.MaxHits > 100 {
		req.MaxHits = 100
	}
	if req.PathPrefix != "" {
		clean := filepath.Clean(req.PathPrefix)
		if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
			return SearchResponse{}, errors.New("path_prefix escapes repo root")
		}
	}
	if req.MinScoreRatio <= 0 {
		req.MinScoreRatio = 0.25
	}
	if req.Deadline <= 0 {
		req.Deadline = defaultDeadlineMs
	}
	r.mu.RLock()
	gen, readiness := r.generation, r.readiness
	r.mu.RUnlock()
	if req.Generation != "" && req.Generation != gen {
		return SearchResponse{}, fmt.Errorf("generation %s not available (current %s)", req.Generation, gen)
	}

	results := make([]ModeResult, 0, len(req.Modes))
	for _, m := range req.Modes {
		results = append(results, r.searchMode(ctx, req, m, gen, readiness))
	}
	overall := "complete"
	anyUsable := false
	for _, res := range results {
		if res.Coverage == "complete" || res.Coverage == "partial" {
			anyUsable = true
		}
		if res.Coverage == "partial" && overall == "complete" {
			overall = "partial"
		}
		if res.Coverage == "unavailable" && overall != "unavailable" {
			overall = "partial"
		}
	}
	if !anyUsable {
		overall = "unavailable"
	}

	var merged []Hit
	for _, res := range results {
		merged = append(merged, res.Hits...)
	}
	sort.SliceStable(merged, func(i, j int) bool {
		if modeRank[merged[i].MatchKind] != modeRank[merged[j].MatchKind] {
			return modeRank[merged[i].MatchKind] < modeRank[merged[j].MatchKind]
		}
		if merged[i].Score != merged[j].Score {
			return merged[i].Score > merged[j].Score
		}
		if merged[i].Path != merged[j].Path {
			return merged[i].Path < merged[j].Path
		}
		return merged[i].LineStart < merged[j].LineStart
	})
	if len(merged) > req.MaxHits {
		merged = merged[:req.MaxHits]
	}
	return SearchResponse{
		Generation: gen, Hits: merged, RequestedModes: req.Modes,
		OverallCoverage: overall, ResultsByMode: results,
	}, nil
}

func emptyResult(mode string) ModeResult {
	return ModeResult{Mode: mode, Coverage: "unavailable", UncoveredScope: []string{}, Hits: []Hit{}}
}

func (r *RepoProvider) searchMode(ctx context.Context, req SearchRequest, mode, gen string, readiness Readiness) ModeResult {
	switch mode {
	case "fts":
		return r.ftsMode(ctx, req, gen, readiness)
	case "path":
		return r.liveMode(ctx, req, "path", gen, readiness)
	case "exact":
		if readiness == ReadinessIndexed && gen != "" {
			return r.indexedExactMode(ctx, req, gen)
		}
		return r.liveMode(ctx, req, "exact", gen, readiness)
	}
	return emptyResult(mode)
}

func (r *RepoProvider) ftsMode(ctx context.Context, req SearchRequest, gen string, readiness Readiness) ModeResult {
	res := emptyResult("fts")
	res.Backend = "fts"
	if gen == "" || readiness != ReadinessIndexed {
		res.CoverageReason = reason("not_indexed")
		res.UncoveredScope = []string{"<repo_root>"}
		return res
	}
	rawTerms := strings.Fields(strings.ToLower(normalizeIdentifiers(req.Query)))
	seenTerm := map[string]bool{}
	terms := []string{}
	for _, t := range rawTerms {
		if !seenTerm[t] {
			seenTerm[t] = true
			terms = append(terms, t)
		}
	}
	if len(terms) == 0 {
		res.CoverageReason = reason("scope_unreadable")
		return res
	}
	and := strings.Join(terms, " AND ")
	rows, err := r.db.QueryContext(ctx,
		`SELECT path, bm25(fts_content) FROM fts_content WHERE fts_content MATCH ? ORDER BY rank LIMIT 40`, and)
	if err != nil {
		rows, err = r.db.QueryContext(ctx,
			`SELECT path, bm25(fts_content) FROM fts_content WHERE fts_content MATCH ? ORDER BY rank LIMIT 40`,
			strings.Join(terms, " OR "))
		if err != nil {
			res.CoverageReason = reason("scope_unreadable")
			return res
		}
	}
	defer rows.Close()
	top := map[string]float64{}
	var genPtr *string
	if gen != "" {
		g := gen
		genPtr = &g
	}
	res.Generation = genPtr
	for rows.Next() {
		var p string
		var rank float64
		if err := rows.Scan(&p, &rank); err != nil {
			continue
		}
		if req.PathPrefix != "" && !strings.HasPrefix(p, req.PathPrefix) {
			continue
		}
		var h string
		_ = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, p).Scan(&h)
		score := rank
		if score < 0 {
			score = -score
		}
		// BM25 favours long, term-dense docs. Root-level rules and
		// troubleshooting entry points are short but authoritative, so weight
		// by the same value ordering used by the index and live scan.
		score *= 1 + 0.08*float64(5-priority(p))
		res.Hits = append(res.Hits, newHit(r.Name, p, h, "fts", score, "", 0, 0))
		if score > top["fts"] {
			top["fts"] = score
		}
	}
	total, selected, hit := r.IndexStats()
	res.ScannedFiles = selected
	res.CandidateFiles = total
	if hit {
		res.Coverage, res.CoverageReason = "partial", reason("scan_limit")
		res.LimitHit = true
		res.UncoveredScope = []string{"<repo_root:unindexed_files>"}
	} else {
		res.Coverage, res.CoverageReason = "complete", nil
	}
	// relevance floor within this match_kind
	floored := res.Hits[:0]
	for _, h := range res.Hits {
		floor := req.MinScoreRatio
		if floor < 0.5 {
			floor = 0.5
		} // OR fallback is noisy; keep only strong hits
		if h.Score >= top["fts"]*floor {
			floored = append(floored, h)
		}
	}
	res.Hits = floored
	return res
}

// indexedExactMode serves exact matching from the committed FTS generation,
// then layers a bounded live check over files not yet in that generation.
func (r *RepoProvider) indexedExactMode(ctx context.Context, req SearchRequest, gen string) ModeResult {
	res := emptyResult("exact")
	res.Backend = "indexed_exact"
	rows, err := r.db.QueryContext(ctx,
		`SELECT path, raw_text FROM fts_content WHERE instr(lower(raw_text), lower(?)) > 0`, req.Query)
	if err != nil {
		res.CoverageReason = reason("scope_unreadable")
		return res
	}
	indexed := map[string]bool{}
	for rows.Next() {
		var p, text string
		if rows.Scan(&p, &text) != nil {
			continue
		}
		if req.PathPrefix != "" && !strings.HasPrefix(p, req.PathPrefix) {
			continue
		}
		idx := strings.Index(strings.ToLower(text), strings.ToLower(req.Query))
		if idx < 0 {
			continue
		}
		line := strings.Count(text[:idx], "\n") + 1
		start, end := excerptLines(text, idx, req.Query)
		var h string
		_ = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, p).Scan(&h)
		indexed[p] = true
		// Value-ordered score: root rules / troubleshooting docs outrank
		// changesets and generated sources for the same exact phrase.
		score := 1.0 + float64(10-priority(p))*0.1
		res.Hits = append(res.Hits, newHit(r.Name, p, h, "exact", score, excerpt(text, start, end), line, line))
	}
	rows.Close()
	// Dirty overlay: live-check a bounded prefix of files outside the generation.
	deadline := time.Now().Add(time.Duration(req.Deadline) * time.Millisecond)
	overlay := 0
	for _, rel := range r.collectPaths() {
		if indexed[rel] {
			continue
		}
		if ctx.Err() != nil || time.Now().After(deadline) || overlay >= defaultScanFiles {
			res.Coverage, res.CoverageReason = "partial", reason("dirty_overlay")
			res.UncoveredScope = []string{"<repo_root:unindexed_files>"}
			break
		}
		b, err := os.ReadFile(filepath.Join(r.Root, rel))
		overlay++
		if err != nil || blockedSensitive(string(b)) {
			continue
		}
		text := string(b)
		if idx := strings.Index(text, req.Query); idx >= 0 {
			line := strings.Count(text[:idx], "\n") + 1
			start, end := excerptLines(text, idx, req.Query)
			var h string
			_ = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, rel).Scan(&h)
			score := 0.9 + float64(10-priority(rel))*0.1
			res.Hits = append(res.Hits, newHit(r.Name, rel, h, "exact", score, excerpt(text, start, end), line, line))
		}
	}
	sort.SliceStable(res.Hits, func(i, j int) bool {
		if res.Hits[i].Score != res.Hits[j].Score {
			return res.Hits[i].Score > res.Hits[j].Score
		}
		return res.Hits[i].Path < res.Hits[j].Path
	})
	if len(res.Hits) > req.MaxHits {
		res.Hits = res.Hits[:req.MaxHits]
		res.LimitHit = true
	}
	if res.Coverage == "unavailable" {
		total, selected, hit := r.IndexStats()
		res.ScannedFiles, res.CandidateFiles = selected, total
		if hit {
			res.Coverage, res.CoverageReason = "partial", reason("scan_limit")
			res.UncoveredScope = []string{"<repo_root:unindexed_files>"}
		} else {
			res.Coverage, res.CoverageReason = "complete", nil
		}
	}
	return res
}

// collectPaths caches the value-ordered path list once; metadata generation
// is cheap and every probe should not re-walk a large tree.
func (r *RepoProvider) collectPaths() []string {
	r.pathCacheOnce.Do(func() {
		var cands []struct {
			path string
			prio int
		}
		_ = filepath.Walk(r.Root, func(p string, info os.FileInfo, err error) error {
			if err != nil || info == nil {
				return nil
			}
			rel, err := filepath.Rel(r.Root, p)
			if err != nil {
				return nil
			}
			if info.IsDir() {
				if rel != "." && denied(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if denied(rel) || !textExt[strings.ToLower(filepath.Ext(rel))] {
				return nil
			}
			cands = append(cands, struct {
				path string
				prio int
			}{rel, priority(rel)})
			return nil
		})
		sort.SliceStable(cands, func(i, j int) bool {
			if cands[i].prio != cands[j].prio {
				return cands[i].prio < cands[j].prio
			}
			return cands[i].path < cands[j].path
		})
		for _, c := range cands {
			r.pathCache = append(r.pathCache, c.path)
		}
	})
	return r.pathCache
}

// liveMode walks the working tree with bounded cost. It is the degraded-mode
// baseline and works with no index at all.
func (r *RepoProvider) liveMode(ctx context.Context, req SearchRequest, mode, gen string, readiness Readiness) ModeResult {
	res := emptyResult(mode)
	res.Backend = "live_scan"
	if gen != "" {
		g := gen
		res.Generation = &g
	}
	deadline := time.Now().Add(time.Duration(req.Deadline) * time.Millisecond)
	q := req.Query
	type cand struct {
		path string
		prio int
	}
	var cands []cand
	limitHit, deadlineHit := false, false
	for _, rel := range r.collectPaths() {
		if req.PathPrefix != "" && !strings.HasPrefix(rel, req.PathPrefix) {
			continue
		}
		cands = append(cands, cand{rel, 0})
	}
	res.CandidateFiles = len(cands)
	if len(cands) > defaultScanFiles {
		cands = cands[:defaultScanFiles]
		limitHit = true
	}
	for _, c := range cands {
		if mode != "path" && (ctx.Err() != nil || time.Now().After(deadline)) {
			deadlineHit = true
			break
		}
		var h string
		if gen != "" {
			_ = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, c.path).Scan(&h)
		}
		if mode == "path" {
			if strings.Contains(c.path, q) {
				res.Hits = append(res.Hits, newHit(r.Name, c.path, h, "path", 1.0, "", 0, 0))
			}
			if len(res.Hits) >= req.MaxHits {
				limitHit = true
				break
			}
			continue
		}
		b, err := os.ReadFile(filepath.Join(r.Root, c.path))
		if err != nil || blockedSensitive(string(b)) {
			continue
		}
		res.ScannedFiles++
		text := string(b)
		if mode == "exact" {
			if idx := strings.Index(text, q); idx >= 0 {
				line := strings.Count(text[:idx], "\n") + 1
				start, end := excerptLines(text, idx, q)
				res.Hits = append(res.Hits, newHit(r.Name, c.path, h, "exact", 1.0,
					excerpt(text, start, end), line, line))
			}
		}
		if len(res.Hits) >= req.MaxHits {
			limitHit = true
			break
		}
	}
	res.LimitHit = limitHit
	res.DeadlineHit = deadlineHit
	switch {
	case deadlineHit:
		res.Coverage, res.CoverageReason = "partial", reason("deadline")
	case limitHit:
		res.Coverage, res.CoverageReason = "partial", reason("scan_limit")
	case readiness == ReadinessIndexed && gen != "":
		res.Coverage, res.CoverageReason = "partial", reason("dirty_overlay")
	default:
		res.Coverage, res.CoverageReason = "complete", nil
	}
	if res.Coverage != "complete" {
		scope := "<repo_root>"
		if req.PathPrefix != "" {
			scope = req.PathPrefix
		}
		res.UncoveredScope = []string{scope}
	}
	return res
}

func newHit(repo, path, hash, kind string, score float64, ex string, ls, le int) Hit {
	if le == 0 {
		le = ls
	}
	return Hit{
		SourceURI: fmt.Sprintf("repo://%s/%s#L%d-L%d", repo, path, ls, le),
		Path:      path, LineStart: ls, LineEnd: le, IndexedHash: hash,
		MatchKind: kind, Score: score, Excerpt: ex,
	}
}

func excerptLines(text string, idx int, q string) (int, int) {
	before := strings.Count(text[:idx], "\n")
	lines := strings.Split(text, "\n")
	start := before - 1
	if start < 0 {
		start = 0
	}
	end := start + 6
	if end > len(lines) {
		end = len(lines)
	}
	return start + 1, end
}

func excerpt(text string, start, end int) string {
	lines := strings.Split(text, "\n")
	if start < 1 {
		start = 1
	}
	if end > len(lines) {
		end = len(lines)
	}
	if start > end {
		return ""
	}
	s := strings.Join(lines[start-1:end], "\n")
	if len(s) > 800 {
		s = s[:800]
	}
	return s
}

// Read always reads the live file, with path normalization and hash consistency.
func (r *RepoProvider) Read(req ReadRequest) (ReadResponse, error) {
	clean := filepath.Clean(req.Path)
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || denied(clean) {
		return ReadResponse{}, errors.New("path escapes repo root or is denied")
	}
	full := filepath.Join(r.Root, clean)
	if resolved, err := filepath.EvalSymlinks(full); err == nil {
		realRoot := r.Root
		if rr, err := filepath.EvalSymlinks(r.Root); err == nil {
			realRoot = rr
		}
		if resolved != realRoot && !strings.HasPrefix(resolved, realRoot+string(filepath.Separator)) {
			return ReadResponse{}, errors.New("symlink escapes repo root")
		}
	}
	b, err := os.ReadFile(full)
	if err != nil {
		return ReadResponse{}, err
	}
	if blockedSensitive(string(b)) {
		return ReadResponse{}, errors.New("blocked_sensitive")
	}
	sum := sha256.Sum256(b)
	live := "sha256:" + hex.EncodeToString(sum[:8])
	var indexed string
	err = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, clean).Scan(&indexed)
	stale := err != nil || indexed != live
	lines := strings.Split(string(b), "\n")
	start, end := req.LineStart, req.LineEnd
	if start <= 0 {
		start = 1
	}
	if end <= 0 || end > len(lines) {
		end = len(lines)
	}
	if end > start+200 {
		end = start + 200
	}
	return ReadResponse{Path: clean, LineStart: start, LineEnd: end, LiveHash: live,
		Excerpt: excerpt(string(b), start, end), IndexStale: stale}, nil
}
