package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	dataDir := env("OTTO_DATA_DIR", "./data")
	token, err := os.ReadFile(filepath.Join(dataDir, "gateway.token"))
	if err != nil {
		fail("cannot read gateway token (is agentd running?): %v", err)
	}
	addr := env("OTTO_ADDR", "127.0.0.1:18741")
	if b, err := os.ReadFile(filepath.Join(dataDir, "gateway.addr")); err == nil {
		addr = strings.TrimSpace(string(b))
	}
	base := "http://" + addr + "/v1"
	client := &http.Client{Timeout: 130 * time.Second}

	args := os.Args[1:]
	if len(args) == 0 {
		usage()
	}
	switch args[0] {
	case "sessions":
		out := call(client, base, string(token), "GET", "/sessions", nil)
		fmt.Println(out)
	case "new":
		out := call(client, base, string(token), "POST", "/sessions", map[string]string{})
		fmt.Println(out)
	case "messages":
		if len(args) < 2 {
			fail("usage: otto messages <session_id>")
		}
		fmt.Println(call(client, base, string(token), "GET", "/sessions/"+args[1]+"/messages", nil))
	case "ask":
		if len(args) < 3 {
			fail("usage: otto ask <session_id> <question...>")
		}
		q := strings.Join(args[2:], " ")
		reqID := fmt.Sprintf("cli-%d", time.Now().UnixNano())
		out := call(client, base, string(token), "POST", "/sessions/"+args[1]+"/runs",
			map[string]string{"content": q, "client_request_id": reqID})
		fmt.Println(out)
	case "run":
		if len(args) < 2 {
			fail("usage: otto run <run_id>")
		}
		fmt.Println(call(client, base, string(token), "GET", "/runs/"+args[1], nil))
	default:
		usage()
	}
}

func call(c *http.Client, base, token, method, path string, body any) string {
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, base+path, r)
	if err != nil {
		fail("%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.Do(req)
	if err != nil {
		fail("%v", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		fail("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return pretty(b)
}

func pretty(b []byte) string {
	var v any
	if json.Unmarshal(b, &v) != nil {
		return string(b)
	}
	out, _ := json.MarshalIndent(v, "", "  ")
	return string(out)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
func fail(format string, a ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", a...)
	os.Exit(1)
}
func usage() {
	fmt.Println("usage: otto sessions | new | messages <session_id> | ask <session_id> <question> | run <run_id>")
	os.Exit(1)
}
