package main

import (
	"bufio"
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
	dataDir := env("DOBBY_DATA_DIR", "./data")
	token, err := os.ReadFile(filepath.Join(dataDir, "gateway.token"))
	if err != nil {
		fail("cannot read gateway token (is agentd running?): %v", err)
	}
	addr := env("DOBBY_ADDR", "127.0.0.1:18741")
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
			fail("usage: dobby messages <session_id>")
		}
		fmt.Println(call(client, base, string(token), "GET", "/sessions/"+args[1]+"/messages", nil))
	case "ask":
		stream := len(args) > 1 && args[1] == "--stream"
		if stream {
			args = append(args[:1], args[2:]...)
		}
		if len(args) < 3 {
			fail("usage: dobby ask [--stream] <session_id> <question...>")
		}
		q := strings.Join(args[2:], " ")
		if stream {
			streamAsk(client, base, string(token), args[1], q)
			return
		}
		reqID := fmt.Sprintf("cli-%d", time.Now().UnixNano())
		out := call(client, base, string(token), "POST", "/sessions/"+args[1]+"/runs",
			map[string]string{"content": q, "client_request_id": reqID})
		fmt.Println(out)
	case "run":
		if len(args) < 2 {
			fail("usage: dobby run <run_id>")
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
	fmt.Println("usage: dobby sessions | new | messages <session_id> | ask <session_id> <question> | run <run_id>")
	os.Exit(1)
}

func streamAsk(c *http.Client, base, token, sessionID, q string) {
	body, _ := json.Marshal(map[string]string{"content": q,
		"client_request_id": fmt.Sprintf("cli-stream-%d", time.Now().UnixNano())})
	req, err := http.NewRequest("POST", base+"/sessions/"+sessionID+"/runs", bytes.NewReader(body))
	if err != nil {
		fail("%v", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	resp, err := c.Do(req)
	if err != nil {
		fail("%v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		fail("http %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev struct {
			Event   string `json:"event"`
			Payload struct {
				Delta  string `json:"delta"`
				Status string `json:"status"`
				Error  string `json:"error"`
			} `json:"payload"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &ev) != nil {
			continue
		}
		switch ev.Event {
		case "token.delta":
			fmt.Print(ev.Payload.Delta)
		case "run.status":
			fmt.Fprintf(os.Stderr, "\n[status %s]\n", ev.Payload.Status)
		case "error":
			fail("stream error: %s", ev.Payload.Error)
		case "final":
			fmt.Println()
		}
	}
}
