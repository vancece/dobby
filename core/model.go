package core

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ModelProvider is the narrow interface the loop needs.
type ModelProvider interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
	ChatStream(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResponse, error)
	Name() string
}

type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"parameters"`
}

type ChatMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type ChatRequest struct {
	Messages []ChatMessage
	Tools    []ToolSpec
}

type ChatResponse struct {
	Content   string
	ToolCalls []ToolCall
	Tokens    int
}

type OpenAICompat struct {
	Endpoint     string
	Model        string
	APIKey       string
	AllowedHosts []string // egress policy: only these hosts may receive context
	useCurl      bool     // use system curl when crypto/tls cannot reach the gateway
	client       *http.Client
}

func NewOpenAICompat(endpoint, model, key string) *OpenAICompat {
	if key == "" {
		key = os.Getenv("DOBBY_MODEL_KEY")
	}
	hosts := []string{"tokenlink.woa.com"}
	if extra := os.Getenv("DOBBY_MODEL_ALLOWED_HOSTS"); extra != "" {
		hosts = append(hosts, strings.Split(extra, ",")...)
	}
	tr := &http.Transport{MaxIdleConns: 10, IdleConnTimeout: 30 * time.Second}
	if os.Getenv("DOBBY_MODEL_DIRECT") == "1" {
		// Bypass broken/managed proxies: the egress allowlist above is the policy.
		tr.Proxy = nil
	}
	return &OpenAICompat{Endpoint: endpoint, Model: model, APIKey: key, AllowedHosts: hosts,
		useCurl: os.Getenv("DOBBY_MODEL_USE_CURL") == "1",
		client:  &http.Client{Timeout: 120 * time.Second, Transport: tr}}
}

func (p *OpenAICompat) Name() string { return p.Model }

func (p *OpenAICompat) buildRequest(ctx context.Context, req ChatRequest, stream bool) (*http.Request, error) {
	if p.APIKey == "" {
		return nil, errors.New("model key not configured (egress is opt-in)")
	}
	u, err := url.Parse(p.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid model endpoint: %w", err)
	}
	allowed := false
	for _, h := range p.AllowedHosts {
		if strings.EqualFold(u.Hostname(), strings.TrimSpace(h)) {
			allowed = true
		}
	}
	if !allowed || u.Scheme != "https" {
		return nil, fmt.Errorf("model egress denied for host %q (policy allowlist)", u.Hostname())
	}
	body := map[string]any{"model": p.Model, "messages": req.Messages, "stream": stream}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{"type": "function", "function": t})
		}
		body["tools"] = tools
	}
	b, _ := json.Marshal(body)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Endpoint, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
	return httpReq, nil
}

// do returns the response body reader. curl is a transport fallback only:
// request shaping, egress allowlist and SSE parsing stay in this package.
func (p *OpenAICompat) do(ctx context.Context, httpReq *http.Request) (io.ReadCloser, error) {
	if !p.useCurl {
		resp, err := p.client.Do(httpReq)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
			resp.Body.Close()
			return nil, fmt.Errorf("model http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))[:300])
		}
		return resp.Body, nil
	}
	body, err := io.ReadAll(httpReq.Body)
	if err != nil {
		return nil, err
	}
	args := []string{"-sS", "--noproxy", "*", "--max-time", "120", "-X", "POST",
		"-H", "Content-Type: application/json",
		"-H", "Authorization: " + httpReq.Header.Get("Authorization"),
		"--data-binary", "@-", httpReq.URL.String()}
	cmd := exec.CommandContext(ctx, "curl", args...)
	cmd.Stdin = bytes.NewReader(body)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &cmdReader{ReadCloser: stdout, wait: func() error {
		err := cmd.Wait()
		if err != nil && stderr.Len() > 0 {
			return fmt.Errorf("curl: %w: %s", err, strings.TrimSpace(stderr.String()))
		}
		return err
	}}, nil
}

type cmdReader struct {
	io.ReadCloser
	wait func() error
}

func (c *cmdReader) Close() error {
	_ = c.ReadCloser.Close()
	return c.wait()
}

// ChatStream parses OpenAI-compatible SSE chunks and projects token deltas.
// SSE is a projection only: the final assistant Message is still committed by
// the Session writer from the aggregated text.
func (p *OpenAICompat) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResponse, error) {
	httpReq, err := p.buildRequest(ctx, req, true)
	if err != nil {
		return ChatResponse{}, err
	}
	body, err := p.do(ctx, httpReq)
	if err != nil {
		return ChatResponse{}, err
	}
	defer body.Close()
	var content strings.Builder
	var calls []ToolCall
	tokens := 0
	buf := make([]byte, 0, 4096)
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string     `json:"content"`
					ToolCalls []ToolCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
			Usage *struct {
				TotalTokens int `json:"total_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil && chunk.Usage.TotalTokens > 0 {
			tokens = chunk.Usage.TotalTokens
		}
		for _, c := range chunk.Choices {
			if c.Delta.Content != "" {
				content.WriteString(c.Delta.Content)
				if onDelta != nil {
					onDelta(c.Delta.Content)
				}
			}
			for _, tc := range c.Delta.ToolCalls {
				if tc.ID != "" {
					calls = append(calls, tc)
				} else if len(calls) > 0 {
					i := len(calls) - 1
					calls[i].Function.Arguments += tc.Function.Arguments
					if tc.Function.Name != "" {
						calls[i].Function.Name = tc.Function.Name
					}
				}
			}
		}
		buf = buf[:0]
	}
	if err := scanner.Err(); err != nil {
		return ChatResponse{}, err
	}
	if tokens == 0 {
		// Streaming usage may be omitted; approximate from the prompt/response.
		tokens = len(strings.Fields(content.String())) + 16
	}
	return ChatResponse{Content: content.String(), ToolCalls: calls, Tokens: tokens}, nil
}

func (p *OpenAICompat) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	httpReq, err := p.buildRequest(ctx, req, false)
	if err != nil {
		return ChatResponse{}, err
	}
	body, err := p.do(ctx, httpReq)
	if err != nil {
		return ChatResponse{}, err
	}
	defer body.Close()
	raw, err := io.ReadAll(io.LimitReader(body, 4<<20))
	if err != nil {
		return ChatResponse{}, err
	}
	var out struct {
		Choices []struct {
			Message ChatMessage `json:"message"`
		} `json:"choices"`
		Usage struct {
			TotalTokens int `json:"total_tokens"`
		} `json:"usage"`
		Error map[string]any `json:"error"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return ChatResponse{}, err
	}
	if out.Error != nil {
		return ChatResponse{}, fmt.Errorf("model error: %v", out.Error)
	}
	if len(out.Choices) == 0 {
		return ChatResponse{}, errors.New("model returned no choices")
	}
	m := out.Choices[0].Message
	return ChatResponse{Content: m.Content, ToolCalls: m.ToolCalls, Tokens: out.Usage.TotalTokens}, nil
}

// StubModel is a deterministic offline provider for tests and local smoke.
type StubModel struct{ Calls int }

func (s *StubModel) Name() string { return "stub" }
func (s *StubModel) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResponse, error) {
	r, err := s.Chat(ctx, req)
	if err == nil && r.Content != "" && onDelta != nil {
		onDelta(r.Content)
	}
	return r, err
}

func (s *StubModel) Chat(_ context.Context, req ChatRequest) (ChatResponse, error) {
	s.Calls++
	last := ""
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == "user" {
			last = req.Messages[i].Content
			break
		}
	}
	if s.Calls == 1 && strings.TrimSpace(last) != "" {
		return ChatResponse{Content: "", ToolCalls: []ToolCall{{
			ID: "call_stub_1", Type: "function",
			Function: ToolFunction{Name: "repo_search", Arguments: `{"query":"` + firstToken(last) + `"}`},
		}}, Tokens: 10}, nil
	}
	return ChatResponse{Content: "根据仓库证据回答（stub）。", Tokens: 10}, nil
}

func firstToken(s string) string {
	for _, f := range strings.Fields(s) {
		if len([]rune(f)) >= 3 {
			return f
		}
	}
	return "repo"
}
