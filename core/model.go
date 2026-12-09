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
	client       *http.Client
}

func NewOpenAICompat(endpoint, model, key string) *OpenAICompat {
	if key == "" {
		key = os.Getenv("OTTO_MODEL_KEY")
	}
	hosts := []string{"tokenlink.woa.com"}
	if extra := os.Getenv("OTTO_MODEL_ALLOWED_HOSTS"); extra != "" {
		hosts = append(hosts, strings.Split(extra, ",")...)
	}
	return &OpenAICompat{Endpoint: endpoint, Model: model, APIKey: key, AllowedHosts: hosts,
		client: &http.Client{Timeout: 120 * time.Second}}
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

// ChatStream parses OpenAI-compatible SSE chunks and projects token deltas.
// SSE is a projection only: the final assistant Message is still committed by
// the Session writer from the aggregated text.
func (p *OpenAICompat) ChatStream(ctx context.Context, req ChatRequest, onDelta func(string)) (ChatResponse, error) {
	httpReq, err := p.buildRequest(ctx, req, true)
	if err != nil {
		return ChatResponse{}, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		return ChatResponse{}, fmt.Errorf("model http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))[:300])
	}
	var content strings.Builder
	var calls []ToolCall
	buf := make([]byte, 0, 4096)
	scanner := bufio.NewScanner(resp.Body)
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
	tokens := 0
	return ChatResponse{Content: content.String(), ToolCalls: calls, Tokens: tokens}, nil
}

func (p *OpenAICompat) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	httpReq, err := p.buildRequest(ctx, req, false)
	if err != nil {
		return ChatResponse{}, err
	}
	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ChatResponse{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return ChatResponse{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return ChatResponse{}, fmt.Errorf("model http %d: %s", resp.StatusCode, strings.TrimSpace(string(raw))[:300])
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
