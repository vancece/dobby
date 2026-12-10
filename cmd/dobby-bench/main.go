// Command dobby-bench records the V0 E-section performance baseline. All
// numbers come from actual measurements on the selected machine and repo.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"syscall"
	"time"

	"github.com/vancece/dobby-agent/core"
)

type Sample struct {
	P50 float64 `json:"p50_ms"`
	P95 float64 `json:"p95_ms"`
	N   int     `json:"n"`
}

type Bench struct {
	GeneratedAt  string            `json:"generated_at"`
	Repo         string            `json:"repo_root"`
	GoVersion    string            `json:"go_version"`
	RootToReady  float64           `json:"root_to_ready_degraded_ms"`
	IndexFirst   float64           `json:"index_first_ms,omitempty"`
	IndexIncr    float64           `json:"index_incremental_ms,omitempty"`
	Searches     map[string]Sample `json:"searches"`
	ContextBuild Sample            `json:"context_build"`
	IdleRSSMB    float64           `json:"idle_rss_mb"`
	SteadyRSSMB  float64           `json:"steady_rss_mb"`
	Notes        []string          `json:"notes,omitempty"`
}

func main() {
	repo := flag.String("repo", ".", "repo root")
	data := flag.String("data", "", "temp data dir")
	samples := flag.Int("samples", 30, "search samples per mode")
	withIndex := flag.Bool("with-index", false, "build an FTS index before indexed measurements")
	out := flag.String("out", "", "write JSON report to this path")
	flag.Parse()

	dir := *data
	if dir == "" {
		var err error
		dir, err = os.MkdirTemp("", "dobby-bench-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
	}
	b := Bench{GeneratedAt: time.Now().UTC().Format(time.RFC3339), Repo: *repo,
		GoVersion: runtime.Version(), Searches: map[string]Sample{}}

	t0 := time.Now()
	rp, err := core.OpenRepo(*repo, filepath.Base(*repo), filepath.Join(dir, "repo", "index.db"))
	if err != nil {
		panic(err)
	}
	defer rp.Close()
	b.RootToReady = ms(t0)
	b.IdleRSSMB = rssMB()

	art, err := core.NewArtifactStore(filepath.Join(dir, "artifacts"))
	if err != nil {
		panic(err)
	}
	store, err := core.OpenStore(filepath.Join(dir, "dobby.db"))
	if err != nil {
		panic(err)
	}
	defer store.Close()
	_ = core.NewEngine(store, rp, &core.StubModel{}, art)

	for _, probe := range []struct{ name, query, mode string }{
		{"degraded_path", "WORKBUDDY", "path"},
		{"degraded_exact", "repo.search", "exact"},
		{"degraded_fts", "ConversationEngine", "fts"},
	} {
		b.Searches[probe.name] = sample(*samples, func() {
			_, _ = rp.Search(context.Background(), core.SearchRequest{Query: probe.query, Modes: []string{probe.mode}})
		})
	}

	if *withIndex {
		t1 := time.Now()
		if err := rp.Index(context.Background()); err != nil {
			b.Notes = append(b.Notes, "index failed: "+err.Error())
		} else {
			b.IndexFirst = ms(t1)
		}
		t2 := time.Now()
		if err := rp.Index(context.Background()); err != nil {
			b.Notes = append(b.Notes, "incremental failed: "+err.Error())
		} else {
			b.IndexIncr = ms(t2)
		}
		for _, probe := range []struct{ name, query, mode string }{
			{"indexed_path", "WORKBUDDY", "path"},
			{"indexed_exact", "repo.search", "exact"},
			{"indexed_fts", "ConversationEngine", "fts"},
		} {
			b.Searches[probe.name] = sample(*samples, func() {
				_, _ = rp.Search(context.Background(), core.SearchRequest{Query: probe.query, Modes: []string{probe.mode}})
			})
		}
	}

	b.ContextBuild = sample(*samples, func() {
		c := &core.Context{Rules: core.LoadRules(*repo)}
		_ = c.SystemPrompt()
	})
	b.SteadyRSSMB = rssMB()

	enc, _ := json.MarshalIndent(b, "", "  ")
	fmt.Println(string(enc))
	if *out != "" {
		_ = os.MkdirAll(filepath.Dir(*out), 0o755)
		if err := os.WriteFile(*out, enc, 0o644); err != nil {
			panic(err)
		}
	}
}

func ms(t time.Time) float64 { return float64(time.Since(t).Microseconds()) / 1000 }

func sample(n int, fn func()) Sample {
	if n < 1 {
		n = 1
	}
	ds := make([]float64, 0, n)
	for i := 0; i < n; i++ {
		t := time.Now()
		fn()
		ds = append(ds, ms(t))
	}
	sort.Float64s(ds)
	return Sample{P50: ds[len(ds)/2], P95: ds[(len(ds)*95)/100], N: n}
}

// rssMB uses getrusage(RUSAGE_SELF).ru_maxrss; macOS reports bytes, Linux KB.
func rssMB() float64 {
	var u syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &u) != nil {
		return 0
	}
	v := float64(u.Maxrss)
	if runtime.GOOS != "darwin" {
		return v / 1024
	}
	return v / (1024 * 1024)
}
