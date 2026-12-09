package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

type Gateway struct {
	Engine  *Engine
	Token   string
	Addr    string
	server  *http.Server
	mu      sync.Mutex
	clients map[string][]chan []byte
}

// NewGateway creates a loopback-only server with a 0600 random bearer token.
func NewGateway(engine *Engine, addr, dataDir string) (*Gateway, error) {
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	if !strings.HasPrefix(addr, "127.0.0.1:") && !strings.HasPrefix(addr, "localhost:") {
		return nil, fmt.Errorf("gateway must bind loopback, got %s", addr)
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	token := hex.EncodeToString(b)
	if dataDir != "" {
		if err := os.MkdirAll(dataDir, 0o700); err != nil {
			return nil, err
		}
		tokenPath := filepath.Join(dataDir, "gateway.token")
		if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
			return nil, err
		}
	}
	g := &Gateway{Engine: engine, Token: token, Addr: addr, clients: map[string][]chan []byte{}}
	engine.Events = g.broadcast
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/sessions", g.sessions)
	mux.HandleFunc("/v1/sessions/", g.sessionSub)
	mux.HandleFunc("/v1/runs/", g.runSub)
	g.server = &http.Server{Handler: g.auth(mux), ReadHeaderTimeout: 5 * time.Second}
	return g, nil
}

func (g *Gateway) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+g.Token {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Start binds loopback and returns the actual address before serving.
func (g *Gateway) Start() (string, error) {
	ln, err := net.Listen("tcp", g.Addr)
	if err != nil {
		return "", err
	}
	g.Addr = ln.Addr().String()
	go func() { _ = g.server.Serve(ln) }()
	return g.Addr, nil
}

func (g *Gateway) ListenAndServe() error {
	_, err := g.Start()
	if err != nil {
		return err
	}
	select {}
}

func (g *Gateway) Shutdown(ctx context.Context) error { return g.server.Shutdown(ctx) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (g *Gateway) sessions(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		var body struct{ AgentID, AgentVersion string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.AgentID == "" {
			body.AgentID = "troubleshooter"
		}
		if body.AgentVersion == "" {
			body.AgentVersion = "0.1.0"
		}
		s, err := g.Engine.Store.CreateSession(body.AgentID, body.AgentVersion)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, s)
	case http.MethodGet:
		list, err := g.Engine.Store.ListSessions()
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, list)
	default:
		http.Error(w, "method not allowed", 405)
	}
}

func (g *Gateway) sessionSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/sessions/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		s, err := g.Engine.Store.GetSession(id)
		if err != nil {
			http.Error(w, "not found", 404)
			return
		}
		writeJSON(w, 200, s)
		return
	}
	if len(parts) == 2 && parts[1] == "messages" && r.Method == http.MethodGet {
		msgs, err := g.Engine.Store.Messages(id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, msgs)
		return
	}
	if len(parts) == 2 && parts[1] == "runs" && r.Method == http.MethodPost {
		var body struct {
			Content         string `json:"content"`
			ClientRequestID string `json:"client_request_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Content == "" || body.ClientRequestID == "" {
			writeJSON(w, 400, map[string]string{"error": "content and client_request_id required"})
			return
		}
		if strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			g.streamRun(w, r, id, body.Content, body.ClientRequestID)
			return
		}
		run, answer, err := g.Engine.Run(r.Context(), id, body.Content, body.ClientRequestID)
		if err == ErrSessionBusy {
			writeJSON(w, 409, map[string]string{"error": "session_busy"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"run_id": run.ID, "status": "completed", "answer": answer,
			"readiness": g.Engine.Repo.Readiness()})
		return
	}
	http.NotFound(w, r)
}

func (g *Gateway) runSub(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/v1/runs/")
	parts := strings.Split(rest, "/")
	if len(parts) == 0 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	if len(parts) == 1 && r.Method == http.MethodGet {
		s, err := g.Engine.Store.RunJSON(id)
		if err != nil {
			http.Error(w, "not found", 404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(s))
		return
	}
	if len(parts) == 2 && parts[1] == "events" && r.Method == http.MethodGet {
		g.sse(w, r, id)
		return
	}
	if len(parts) == 2 && parts[1] == "cancel" && r.Method == http.MethodPost {
		g.cancel(w, id)
		return
	}
	http.NotFound(w, r)
}

func (g *Gateway) subscribe(runID string) chan []byte {
	ch := make(chan []byte, 32)
	g.mu.Lock()
	g.clients[runID] = append(g.clients[runID], ch)
	g.mu.Unlock()
	return ch
}

func (g *Gateway) broadcast(runID, event string, payload any) {
	b, _ := json.Marshal(map[string]any{"run_id": runID, "event": event,
		"attempt": 1, "seq": time.Now().UnixNano(), "payload": payload})
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, ch := range g.clients[runID] {
		select {
		case ch <- b:
		default:
		}
	}
}

// SSE sends the latest snapshot first, then live events. It is not history.
func (g *Gateway) sse(w http.ResponseWriter, r *http.Request, runID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "sse unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	ch := g.subscribe(runID)
	defer func() {
		g.mu.Lock()
		list := g.clients[runID]
		for i, c := range list {
			if c == ch {
				g.clients[runID] = append(list[:i], list[i+1:]...)
			}
		}
		g.mu.Unlock()
	}()
	if run, err := g.Engine.Store.GetRun(runID); err == nil {
		b, _ := json.Marshal(run)
		fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", b)
		flusher.Flush()
	}
	for {
		select {
		case <-r.Context().Done():
			return
		case b := <-ch:
			fmt.Fprintf(w, "event: run\ndata: %s\n\n", b)
			flusher.Flush()
		}
	}
}

// streamRun projects token deltas and final state onto the caller's SSE stream
// while the Run executes. The JSON contract stays unchanged for other clients.
func (g *Gateway) streamRun(w http.ResponseWriter, r *http.Request, sessionID, content, clientRequestID string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "sse unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	emit := func(event string, payload any) {
		b, _ := json.Marshal(map[string]any{"event": event, "attempt": 1, "payload": payload})
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
		flusher.Flush()
	}
	_, answer, err := g.Engine.RunWithEvents(r.Context(), sessionID, content, clientRequestID, emit)
	if err == ErrSessionBusy {
		emit("error", map[string]string{"error": "session_busy"})
		return
	}
	if err != nil {
		emit("error", map[string]string{"error": err.Error()})
		return
	}
	emit("final", map[string]any{"answer": answer, "readiness": g.Engine.Repo.Readiness()})
}

func (g *Gateway) cancel(w http.ResponseWriter, runID string) {
	run, err := g.Engine.Store.GetRun(runID)
	if err != nil {
		http.Error(w, "not found", 404)
		return
	}
	terminal := map[string]bool{"completed": true, "failed": true, "cancelled": true}
	if terminal[run.Status] {
		_ = g.Engine.Store.Audit(runID, run.Attempt, "cancel_noop", run.Status)
		writeJSON(w, 200, map[string]any{"run_id": runID, "status": run.Status, "noop": true})
		return
	}
	// converged CAS: running/waiting -> cancelling -> cancelled
	_ = g.Engine.Store.Transition(runID, run.Status, "cancelling", nil)
	_ = g.Engine.Store.Transition(runID, "cancelling", "cancelled", nil)
	_, _ = g.Engine.Store.DB().Exec(`UPDATE sessions SET active_run_id=NULL, active_attempt=0 WHERE active_run_id=?`, runID)
	_ = g.Engine.Store.Audit(runID, run.Attempt, "cancel", run.Status)
	g.broadcast(runID, "run.status", map[string]any{"status": "cancelled", "attempt": 1})
	writeJSON(w, 200, map[string]any{"run_id": runID, "status": "cancelled", "noop": false})
}
