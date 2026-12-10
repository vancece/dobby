package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/vancece/dobby-agent/core"
)

func main() {
	dataDir := env("DOBBY_DATA_DIR", "./data")
	repoRoot := env("DOBBY_REPO_ROOT", ".")
	addr := env("DOBBY_ADDR", "127.0.0.1:18741")
	endpoint := env("DOBBY_MODEL_ENDPOINT", "https://tokenlink.woa.com/openapi/v1/chat/completions")
	model := env("DOBBY_MODEL", "hy4")

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		log.Fatal(err)
	}
	store, err := core.OpenStore(filepath.Join(dataDir, "dobby.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer store.Close()
	repo, err := core.OpenRepo(repoRoot, filepath.Base(repoRoot), filepath.Join(dataDir, "repo", "index.db"))
	if err != nil {
		log.Fatal(err)
	}
	defer repo.Close()
	artifacts, err := core.NewArtifactStore(filepath.Join(dataDir, "artifacts"))
	if err != nil {
		log.Fatal(err)
	}

	var provider core.ModelProvider = &core.StubModel{}
	if key := os.Getenv("DOBBY_MODEL_KEY"); key != "" {
		provider = core.NewOpenAICompat(endpoint, model, key)
		fmt.Println("cloud model enabled (explicit opt-in)")
	} else {
		fmt.Println("no model key: using stub provider (local_only)")
	}
	engine := core.NewEngine(store, repo, provider, artifacts)
	gw, err := core.NewGateway(engine, addr, dataDir)
	if err != nil {
		log.Fatal(err)
	}
	// Background FTS build never blocks the first answer.
	repo.IndexAsync()

	fmt.Printf("dobby agentd listening on %s (repo readiness=%s)\n", addr, repo.Readiness())
	fmt.Printf("token file: %s\n", filepath.Join(dataDir, "gateway.token"))

	bound, err := gw.Start()
	if err != nil {
		log.Fatal(err)
	}
	// Publish the real bound address for the CLI.
	if err := os.WriteFile(filepath.Join(dataDir, "gateway.addr"), []byte(bound), 0o600); err != nil {
		log.Printf("addr file: %v", err)
	}
	fmt.Printf("bound %s\n", bound)

	ch := make(chan os.Signal, 1)
	signal.Notify(ch, syscall.SIGINT, syscall.SIGTERM)
	<-ch
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = gw.Shutdown(ctx)
	fmt.Println("agentd stopped")
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
