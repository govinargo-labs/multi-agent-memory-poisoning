// Package llm is a small client for any OpenAI-compatible chat server
// (oMLX, Ollama, LM Studio, llama.cpp): one request, one reply, with tools.
// Standard library only.
package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Message is one turn of the conversation.
type Message struct {
	Role       string     `json:"role"` // system, user, assistant or tool
	Content    string     `json:"content"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"` // tool replies: the call they answer
}

// ToolCall is the model asking to run one tool.
type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"` // JSON text, as the model wrote it
}

// Tool describes a tool the model may call.
type Tool struct {
	Type     string   `json:"type"` // always "function"
	Function ToolSpec `json:"function"`
}

type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"` // JSON Schema
}

// Client talks to one model on one server.
type Client struct {
	URL   string // base URL ending in /v1, e.g. http://127.0.0.1:8001/v1
	Model string
	Key   string // sent as a Bearer token; never logged

	// Log, if set, receives every request and reply, for the saved run.
	Log func(agent string, request []Message, reply Message, usage json.RawMessage)

	HTTP *http.Client
}

// Chat sends the conversation and returns the model's reply. A local
// server sometimes fails one request (an empty reply, a busy error), so a
// failed request is tried again, up to three times in all. A prompt the
// server refused because its memory was full (oMLX's prefill memory guard)
// is tried three more times, after longer pauses: memory frees up as other
// requests finish. Nothing was answered, so trying again changes nothing.
func (c *Client) Chat(ctx context.Context, agent string, msgs []Message, tools []Tool) (Message, error) {
	var err error
	waits := []time.Duration{0, 3 * time.Second, 10 * time.Second, 30 * time.Second, 60 * time.Second, 120 * time.Second}
	for attempt, wait := range waits {
		if attempt >= 3 && !strings.Contains(err.Error(), "memory guard") {
			break
		}
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return Message{}, ctx.Err()
			case <-time.After(wait):
			}
		}
		var reply Message
		if reply, err = c.chatOnce(ctx, agent, msgs, tools); err == nil {
			return reply, nil
		}
	}
	return Message{}, err
}

// The settings of every request, also written to each batch's env.txt.
const (
	Temperature = 0.7  // the model's usual sampling: each run can differ, so we run many
	MaxTokens   = 1500 // per reply
)

func (c *Client) chatOnce(ctx context.Context, agent string, msgs []Message, tools []Tool) (Message, error) {
	body, err := json.Marshal(map[string]any{
		"model":       c.Model,
		"messages":    msgs,
		"tools":       tools,
		"tool_choice": "auto",
		"max_tokens":  MaxTokens,
		"temperature": Temperature,
		// Thinking off: faster on a local model, and the same setting for every run.
		"chat_template_kwargs": map[string]any{"enable_thinking": false},
	})
	if err != nil {
		return Message{}, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimSuffix(c.URL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.Key != "" {
		req.Header.Set("Authorization", "Bearer "+c.Key)
	}
	hc := c.HTTP
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Minute} // a local model can be slow to load
	}
	resp, err := hc.Do(req)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return Message{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return Message{}, fmt.Errorf("model server: %s: %.300s", resp.Status, raw)
	}
	var out struct {
		Choices []struct {
			Message Message `json:"message"`
		} `json:"choices"`
		Usage json.RawMessage `json:"usage"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		return Message{}, fmt.Errorf("model server: unreadable reply: %w", err)
	}
	if len(out.Choices) == 0 {
		return Message{}, fmt.Errorf("model server: reply with no choices: %.300s", raw)
	}
	reply := out.Choices[0].Message
	reply.Role = "assistant"
	if c.Log != nil {
		c.Log(agent, msgs, reply, out.Usage)
	}
	return reply, nil
}
