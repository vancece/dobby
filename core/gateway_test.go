package core

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"
)

func TestGatewayAuthIdempotencyAndBusy(t *testing.T) {
	e := newTestEngine(t)
	dir := t.TempDir()
	g, err := NewGateway(e, "127.0.0.1:0", dir)
	if err != nil {
		t.Fatal(err)
	}
	addr, err := g.Start()
	if err != nil {
		t.Fatal(err)
	}
	defer g.Shutdown(context.Background())
	base := "http://" + addr + "/v1"
	cli := &http.Client{Timeout: 10 * time.Second}

	// no token / wrong token
	for _, tok := range []string{"", "wrong"} {
		req, _ := http.NewRequest("GET", base+"/sessions", nil)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 401 {
			t.Fatalf("token %q got %d", tok, resp.StatusCode)
		}
	}

	do := func(method, path string, body any) (int, map[string]any) {
		var payload []byte
		if body != nil {
			payload, _ = json.Marshal(body)
		}
		req, _ := http.NewRequest(method, base+path, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+g.Token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}
	code, sess := do("POST", "/sessions", map[string]any{})
	if code != 201 {
		t.Fatalf("create session %d", code)
	}
	sid, _ := sess["session_id"].(string)
	code, first := do("POST", "/sessions/"+sid+"/runs", map[string]any{"content": "q", "client_request_id": "fixed"})
	if code != 201 {
		t.Fatalf("first run %d %v", code, first)
	}
	code, second := do("POST", "/sessions/"+sid+"/runs", map[string]any{"content": "q", "client_request_id": "fixed"})
	if code != 201 || first["run_id"] != second["run_id"] {
		t.Fatalf("idempotency broken: %v vs %v", first, second)
	}
	rid, _ := first["run_id"].(string)
	code, run := do("GET", "/runs/"+rid, nil)
	if code != 200 || run["status"] != "completed" {
		t.Fatalf("run get %d %v", code, run)
	}
	req, _ := http.NewRequest("GET", base+"/sessions/"+sid+"/messages", nil)
	req.Header.Set("Authorization", "Bearer "+g.Token)
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var msgs []map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&msgs)
	if len(msgs) != 2 {
		t.Fatalf("messages=%d want 2", len(msgs))
	}
}
