package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

// ModelProvider is the narrow interface the loop needs.
type ModelProvider interface {
	Chat(ctx context.Context, req ChatRequest) (ChatResponse, error)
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
	Endpoint string
	Model    string
	APIKey   string
	client   *http.Client
}

func NewOpenAICompat(endpoint, model, key string) *OpenAICompat {
	if key == "" {
		key = os.Getenv("OTTO_MODEL_KEY")
	}
	return &OpenAICompat{Endpoint: endpoint, Model: model, APIKey: key,
		client: &http.Client{Timeout: 120 * time.Second}}
}

func (p *OpenAICompat) Name() string { return p.Model }

func (p *OpenAICompat) Chat(ctx context.Context, req ChatRequest) (ChatResponse, error) {
	if p.APIKey == "" {
		return ChatResponse{}, errors.New("model key not configured (egress is opt-in)")
	}
	body := map[string]any{"model": p.Model, "messages": req.Messages, "stream": false}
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
		return ChatResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+p.APIKey)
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
