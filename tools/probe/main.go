// Command probe measures FTS5 tokenizer behavior and retrieval quality on a
// fixed repo snapshot. It is a V0 measurement tool, not part of agentd.
package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

type probe struct {
	ID           string   `json:"id"`
	Query        string   `json:"query"`
	Mode         string   `json:"mode"`
	Expected     []string `json:"expected"`
	Forbidden    []string `json:"forbidden"`
	PathPrefix   string   `json:"path_prefix"`
	IndexGen     string   `json:"index_generation"`
}

type result struct {
	ID       string   `json:"id"`
	Mode     string   `json:"mode"`
	Hits     []string `json:"hits"`
	Recall   float64  `json:"recall_at_10"`
	MRR      float64  `json:"mrr"`
	NoiseRate float64 `json:"noise_rate"`
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: probe <tokenize|index|run> <args...>")
		os.Exit(2)
	}
	switch os.Args[1] {
	case "tokenize":
		tokenize(os.Args[2:])
	case "index":
		index(os.Args[2], os.Args[3])
	case "run":
		run(os.Args[2], os.Args[3])
	default:
		fmt.Fprintln(os.Stderr, "unknown command")
		os.Exit(2)
	}
}

func open(db string) *sql.DB {
	d, err := sql.Open("sqlite", db)
	if err != nil {
		panic(err)
	}
	return d
}

// tokenize shows what unicode61 actually does to identifiers and CJK text.
func tokenize(args []string) {
	d := open(":memory:")
	defer d.Close()
	must(d.Exec(`CREATE VIRTUAL TABLE t USING fts5(x, tokenize='unicode61')`))
	must(d.Exec(`CREATE VIRTUAL TABLE t_vocab USING fts5vocab(t, instance)`))
	for _, s := range args {
		must(d.Exec(`INSERT INTO t(x) VALUES(?)`, s))
	}
	rows, err := d.Query(`SELECT term, doc, col FROM t_vocab ORDER BY term`)
	if err != nil {
		panic(err)
	}
	defer rows.Close()
	for rows.Next() {
		var term string
		var doc int
		var col string
		
		must0(rows.Scan(&term, &doc, &col))
		fmt.Printf("%s\tdoc=%d col=%s\n", term, doc, col)
	}
}

func index(root, db string) {
	_ = os.Remove(db)
	d := open(db)
	defer d.Close()
	must(d.Exec(`CREATE VIRTUAL TABLE docs USING fts5(path, content, tokenize='unicode61')`))
	must(d.Exec(`CREATE TABLE meta(key TEXT PRIMARY KEY, value TEXT)`))

	skip := []string{".git", "node_modules", "bazel-bin", "bazel-out", "bazel-genie", "bazel-testlogs", "blogs", ".changeset", "data", "vendor", ".workbuddy", "eval", "tests"}
	exts := map[string]bool{".md": true, ".yml": true, ".yaml": true, ".go": true, ".ts": true, ".tsx": true, ".mjs": true}
	count := 0
	must0(filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Size() > 512*1024 {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		for _, s := range skip {
			if rel == s || strings.HasPrefix(rel, s+"/") {
				return nil
			}
		}
		if !exts[strings.ToLower(filepath.Ext(p))] {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		must(d.Exec(`INSERT INTO docs(path, content) VALUES(?, ?)`, rel, string(b)))
		count++
		return nil
	}))
	must(d.Exec(`INSERT INTO meta(key,value) VALUES('files', ?)`, fmt.Sprint(count)))
	fmt.Printf("indexed %d files into %s\n", count, db)
}

func run(db, probesFile string) {
	d := open(db)
	defer d.Close()
	b, err := os.ReadFile(probesFile)
	if err != nil {
		panic(err)
	}
	var suite struct {
		RepoCommit string  `json:"repo_commit"`
		K          int     `json:"k"`
		Probes     []probe `json:"probes"`
	}
	if err := json.Unmarshal(b, &suite); err != nil {
		panic(err)
	}
	ps := suite.Probes
	var out []result
	for _, p := range ps {
		hits := query(d, p)
		out = append(out, score(p, hits))
	}
	var sumR, sumM, sumN float64
	for _, r := range out {
		sumR += r.Recall
		sumM += r.MRR
		sumN += r.NoiseRate
	}
	n := float64(len(out))
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(map[string]any{
		"probes": len(out), "k": 10,
		"mean_recall_at_10": sumR / n, "mean_mrr": sumM / n, "mean_noise_rate": sumN / n,
		"results": out,
	})
}

func query(d *sql.DB, p probe) []string {
	var rows *sql.Rows
	var err error
	switch p.Mode {
	case "path":
		rows, err = d.Query(`SELECT path FROM docs WHERE path LIKE ? LIMIT 10`, "%"+p.Query+"%")
	case "exact":
		rows, err = d.Query(`SELECT path FROM docs WHERE docs MATCH ? LIMIT 10`, `content : "`+strings.ReplaceAll(p.Query, `"`, `""`)+`"`)
	default: // fts
		q := strings.Join(strings.Fields(p.Query), " OR ")
		rows, err = d.Query(`SELECT path FROM docs WHERE docs MATCH ? ORDER BY rank LIMIT 10`, q)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	var hits []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err == nil {
			hits = append(hits, s)
		}
	}
	return hits
}

func score(p probe, hits []string) result {
	want := map[string]bool{}
	for _, e := range p.Expected {
		want[e] = true
	}
	ban := map[string]bool{}
	for _, e := range p.Forbidden {
		ban[e] = true
	}
	found, noise, firstRank := 0, 0, 0.0
	for i, h := range hits {
		if want[h] {
			found++
			if firstRank == 0 {
				firstRank = 1 / float64(i+1)
			}
		} else {
			noise++
		}
		if ban[h] {
			noise++
		}
	}
	recall := 0.0
	if len(want) > 0 {
		recall = float64(found) / float64(len(want))
	}
	nr := 0.0
	if len(hits) > 0 {
		nr = float64(noise) / float64(len(hits))
	}
	return result{ID: p.ID, Mode: p.Mode, Hits: hits, Recall: recall, MRR: firstRank, NoiseRate: nr}
}

func must(_ sql.Result, err error) {
	if err != nil {
		panic(err)
	}
}
func must0(err error) {
	if err != nil {
		panic(err)
	}
}
