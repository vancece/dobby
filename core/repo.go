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
	"unicode"

	_ "modernc.org/sqlite"
)

// SearchRequest matches docs/agent-repo.md §2.
type SearchRequest struct {
	Query         string   `json:"query"`
	Modes         []string `json:"modes"`
	PathPrefix    string   `json:"path_prefix,omitempty"`
	MaxHits       int      `json:"max_hits,omitempty"`
	Generation    string   `json:"index_generation,omitempty"`
	MinScoreRatio float64  `json:"min_score_ratio,omitempty"` // relative relevance floor
}

type Hit struct {
	SourceURI  string  `json:"source_uri"`
	Path       string  `json:"path"`
	LineStart  int     `json:"line_start"`
	LineEnd    int     `json:"line_end"`
	IndexedHash string `json:"indexed_hash"`
	MatchKind  string  `json:"match_kind"`
	Score      float64 `json:"score"`
	Excerpt    string  `json:"excerpt"`
}

type SearchResponse struct {
	Generation string `json:"generation"`
	Hits       []Hit  `json:"hits"`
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

// RepoProvider is the V0 in-process knowledge provider. It owns its index.db.
type RepoProvider struct {
	Root       string
	Name       string
	db         *sql.DB
	generation string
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

const maxFileBytes = 512 * 1024

// OpenRepo opens or creates the provider-owned index store.
func OpenRepo(root, name, indexPath string) (*RepoProvider, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(indexPath), 0o700); err != nil {
		return nil, err
	}
	// Best effort: shared temp dirs may not allow chmod; data/ in a real
	// deployment is created by us and stays 0700.
	_ = os.Chmod(filepath.Dir(indexPath), 0o700)
	db, err := sql.Open("sqlite", indexPath)
	if err != nil {
		return nil, err
	}
	if err := migrateRepo(db); err != nil {
		db.Close()
		return nil, err
	}
	r := &RepoProvider{Root: abs, Name: name, db: db}
	var g string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key='generation'`).Scan(&g); err == nil {
		r.generation = g
	}
	return r, nil
}

func migrateRepo(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE IF NOT EXISTS files(path TEXT PRIMARY KEY, content_hash TEXT, byte_size INTEGER, generation TEXT, source_class TEXT)`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS fts_content USING fts5(path, raw_text, normalized_identifiers, tokenize='unicode61')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

func (r *RepoProvider) Close() error { return r.db.Close() }
func (r *RepoProvider) Generation() string { return r.generation }

// Index scans the repo with content-hash incremental updates and commits a new generation.
func (r *RepoProvider) Index(ctx context.Context) error {
	next := "repo-index:1"
	if r.generation != "" {
		var n int
		fmt.Sscanf(r.generation, "repo-index:%d", &n)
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
	seen := map[string]bool{}
	count := 0
	tx, err := r.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	err = filepath.Walk(r.Root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info == nil || info.IsDir() || info.Size() > maxFileBytes || info.Size() == 0 {
			return nil
		}
		rel, err := filepath.Rel(r.Root, p)
		if err != nil || denied(rel) || !textExt[strings.ToLower(filepath.Ext(rel))] {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil || blockedSensitive(string(b)) {
			return nil
		}
		seen[rel] = true
		sum := sha256.Sum256(b)
		hash := "sha256:" + hex.EncodeToString(sum[:8])
		if existing[rel] == hash {
			return nil
		}
		if err := upsertFileTx(tx, rel, hash, len(b), next, string(b)); err != nil {
			return err
		}
		count++
		return nil
	})
	if err != nil {
		return err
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
	if _, err := tx.Exec(`INSERT INTO meta(key,value) VALUES('generation',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, next); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.generation = next
	return nil
}

func upsertFileTx(tx *sql.Tx, rel, hash string, size int, gen, content string) error {
	if _, err := tx.Exec(`DELETE FROM fts_content WHERE path=?`, rel); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO fts_content(path,raw_text,normalized_identifiers) VALUES(?,?,?)`,
		rel, content, normalizeIdentifiers(content)); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO files(path,content_hash,byte_size,generation,source_class) VALUES(?,?,?,?,?)
		ON CONFLICT(path) DO UPDATE SET content_hash=excluded.content_hash, byte_size=excluded.byte_size, generation=excluded.generation`,
		rel, hash, size, gen, classify(rel)); err != nil {
		return err
	}
	return nil
}

func denied(rel string) bool {
	for _, d := range defaultDeny {
		if rel == d || strings.HasPrefix(rel, d+"/") || strings.Contains(rel, "/"+d+"/") {
			return true
		}
	}
	base := filepath.Base(rel)
	if strings.HasPrefix(base, ".env") || strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key") {
		return true
	}
	return false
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

var identSep = regexp.MustCompile(`[^A-Za-z0-9]+`)

// normalizeIdentifiers lowercases, splits camelCase boundaries and normalizes separators.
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
	parts = append(parts, string(runes[start:]))
	return parts
}

var modeRank = map[string]int{"exact": 0, "path": 1, "fts": 2}

// Search implements path, exact and fts modes with a stable merge priority.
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
	gen := r.generation
	if req.Generation != "" && req.Generation != gen {
		return SearchResponse{}, fmt.Errorf("generation %s not available (current %s)", req.Generation, gen)
	}

	var hits []Hit
	for _, m := range req.Modes {
		h, err := r.searchMode(ctx, req, m)
		if err != nil {
			return SearchResponse{}, err
		}
		hits = append(hits, h...)
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if modeRank[hits[i].MatchKind] != modeRank[hits[j].MatchKind] {
			return modeRank[hits[i].MatchKind] < modeRank[hits[j].MatchKind]
		}
		if hits[i].Score != hits[j].Score {
			return hits[i].Score > hits[j].Score
		}
		if hits[i].Path != hits[j].Path {
			return hits[i].Path < hits[j].Path
		}
		return hits[i].LineStart < hits[j].LineStart
	})
	// relevance floor within each match_kind
	floored := make([]Hit, 0, len(hits))
	top := map[string]float64{}
	for _, h := range hits {
		if h.Score > top[h.MatchKind] {
			top[h.MatchKind] = h.Score
		}
	}
	for _, h := range hits {
		if h.Score >= top[h.MatchKind]*req.MinScoreRatio {
			floored = append(floored, h)
		}
	}
	if len(floored) > req.MaxHits {
		floored = floored[:req.MaxHits]
	}
	return SearchResponse{Generation: gen, Hits: floored}, nil
}

func (r *RepoProvider) searchMode(ctx context.Context, req SearchRequest, mode string) ([]Hit, error) {
	prefix := req.PathPrefix
	switch mode {
	case "path":
		rows, err := r.db.QueryContext(ctx,
			`SELECT path, content_hash FROM files WHERE path LIKE ? ORDER BY path LIMIT 100`, "%"+req.Query+"%")
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []Hit
		for rows.Next() {
			var p, h string
			if err := rows.Scan(&p, &h); err != nil {
				continue
			}
			if prefix != "" && !strings.HasPrefix(p, prefix) {
				continue
			}
			out = append(out, newHit(r.Name, p, h, "path", 1.0, "", 0, 0))
		}
		return out, nil
	case "exact":
		return r.exactSearch(ctx, req)
	case "fts":
		return r.ftsSearch(ctx, req)
	}
	return nil, nil
}

func (r *RepoProvider) exactSearch(ctx context.Context, req SearchRequest) ([]Hit, error) {
	q := strings.TrimSpace(req.Query)
	// Narrow candidates with FTS5 first, then verify the literal in the live file.
	// unicode61 keeps a Chinese whole sentence as one token, so a phrase query
	// still works for CJK while identifiers use the normalized column.
	terms := strings.Fields(normalizeIdentifiers(q))
	match := ""
	if len(terms) > 0 {
		parts := make([]string, 0, len(terms))
		for _, t := range terms {
			parts = append(parts, "normalized_identifiers : "+quoteFTS(t))
		}
		match = strings.Join(parts, " AND ")
		if len(parts) > 4 { // avoid an overly strict AND for long queries
			match = strings.Join(parts[:4], " AND ")
		}
	} else {
		match = "raw_text : " + quoteFTS(q)
	}
	rows, err := r.db.QueryContext(ctx,
		`SELECT path FROM fts_content WHERE fts_content MATCH ? ORDER BY rowid LIMIT 200`, match)
	if err != nil {
		return nil, nil
	}
	var candidates []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err == nil {
			candidates = append(candidates, p)
		}
	}
	rows.Close()
	var out []Hit
	for _, p := range candidates {
		if req.PathPrefix != "" && !strings.HasPrefix(p, req.PathPrefix) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(r.Root, p))
		if err != nil {
			continue
		}
		text := string(b)
		idx := strings.Index(text, q)
		if idx < 0 {
			continue
		}
		var h string
		_ = r.db.QueryRow(`SELECT content_hash FROM files WHERE path=?`, p).Scan(&h)
		hitLine := strings.Count(text[:idx], "\n") + 1
		start, end := excerptLines(text, idx, q)
		out = append(out, newHit(r.Name, p, h, "exact", 1.0, excerpt(text, start, end), hitLine, hitLine))
	}
	return out, nil
}

func quoteFTS(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func (r *RepoProvider) ftsSearch(ctx context.Context, req SearchRequest) ([]Hit, error) {
	terms := strings.Fields(strings.ToLower(normalizeIdentifiers(req.Query)))
	if len(terms) == 0 {
		return nil, nil
	}
	// Coverage discount: AND-like ranking via bm25 with all terms, then OR fallback.
	and := strings.Join(terms, " AND ")
	rows, err := r.db.QueryContext(ctx,
		`SELECT path, bm25(fts_content) AS rank FROM fts_content WHERE fts_content MATCH ? ORDER BY rank LIMIT 100`, and)
	if err != nil {
		rows, err = r.db.QueryContext(ctx,
			`SELECT path, bm25(fts_content) AS rank FROM fts_content WHERE fts_content MATCH ? ORDER BY rank LIMIT 100`,
			strings.Join(terms, " OR "))
		if err != nil {
			return nil, nil
		}
	}
	defer rows.Close()
	var out []Hit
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
		score := -rank // bm25 returns negative values in SQLite
		if score < 0 {
			score = -score
		}
		out = append(out, newHit(r.Name, p, h, "fts", score, "", 0, 0))
	}
	return out, nil
}

func newHit(repo, path, hash, kind string, score float64, ex string, ls, le int) Hit {
	if le == 0 {
		le = ls
	}
	return Hit{
		SourceURI:   fmt.Sprintf("repo://%s/%s#L%d-L%d", repo, path, ls, le),
		Path:        path,
		LineStart:   ls,
		LineEnd:     le,
		IndexedHash: hash,
		MatchKind:   kind,
		Score:       score,
		Excerpt:     ex,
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
	return ReadResponse{
		Path: clean, LineStart: start, LineEnd: end, LiveHash: live,
		Excerpt: excerpt(string(b), start, end), IndexStale: stale,
	}, nil
}
