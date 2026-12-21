// Package openaicompat is a model adapter for the OpenAI Chat Completions API
// and the servers that copy it: OpenAI, OpenRouter, vLLM, Ollama and Kronk.
package openaicompat

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strconv"
	"strings"

	"github.com/serhii12/keelson/foundation/llm"
	"github.com/serhii12/keelson/foundation/secret"
)

// DefaultBaseURL is the OpenAI API.
const DefaultBaseURL = "https://api.openai.com/v1"

// Config configures a Client.
type Config struct {
	// BaseURL ends before /chat/completions, for example http://kronk:11435/v1.
	BaseURL string
	APIKey  secret.String
	Model   string
	// Provider is the gen_ai.provider.name value. Empty means "openai".
	Provider string
	Client   *http.Client
}

// Client calls POST {BaseURL}/chat/completions without streaming.
type Client struct {
	cfg Config
}

// New returns a Client.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Provider == "" {
		cfg.Provider = "openai"
	}
	if cfg.Client == nil {
		cfg.Client = http.DefaultClient
	}
	return &Client{cfg: cfg}
}

type chatRequest struct {
	Model     string        `json:"model"`
	Messages  []wireMessage `json:"messages"`
	Tools     []wireTool    `json:"tools,omitempty"`
	MaxTokens int           `json:"max_tokens,omitempty"`
}

type wireMessage struct {
	Role       string         `json:"role"`
	Content    *string        `json:"content"`
	ToolCalls  []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID string         `json:"tool_call_id,omitempty"`
}

type wireToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function wireFunction `json:"function"`
}

type wireFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type wireTool struct {
	Type     string  `json:"type"`
	Function wireDef `json:"function"`
}

type wireDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  jsontext.Value `json:"parameters"`
}

type chatResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   *string `json:"content"`
			ToolCalls []struct {
				ID       string `json:"id"`
				Function struct {
					Name      string         `json:"name"`
					Arguments jsontext.Value `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage struct {
		PromptTokens        int `json:"prompt_tokens"`
		CompletionTokens    int `json:"completion_tokens"`
		PromptTokensDetails struct {
			CachedTokens int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

// Chat sends one chat call.
func (c *Client) Chat(ctx context.Context, req llm.Request) (resp llm.Response, err error) {
	ctx, span := llm.StartSpan(ctx, c.cfg.Provider, c.cfg.Model, c.cfg.BaseURL, req.MaxTokens)
	defer func() { span.End(resp, err) }()

	header := http.Header{}
	if !c.cfg.APIKey.IsZero() {
		header.Set("Authorization", "Bearer "+c.cfg.APIKey.Reveal())
	}

	var out chatResponse
	if err := llm.PostJSON(ctx, c.cfg.Client, c.cfg.BaseURL+"/chat/completions", header, c.wireRequest(req), &out); err != nil {
		return llm.Response{}, err
	}
	if len(out.Choices) == 0 {
		return llm.Response{}, &llm.StatusError{Code: http.StatusBadGateway}
	}

	choice := out.Choices[0]
	msg := llm.Message{Role: llm.RoleAssistant}
	if choice.Message.Content != nil {
		msg.Content = *choice.Message.Content
	}
	for i, tc := range choice.Message.ToolCalls {
		id := tc.ID
		if id == "" {
			id = "call_" + strconv.Itoa(i) // some local servers omit the id
		}
		msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{
			ID:        id,
			Name:      tc.Function.Name,
			Arguments: arguments(tc.Function.Arguments),
		})
	}

	return llm.Response{
		Message:    msg,
		StopReason: choice.FinishReason,
		Model:      out.Model,
		ID:         out.ID,
		Usage: llm.Usage{
			InputTokens:     out.Usage.PromptTokens,
			OutputTokens:    out.Usage.CompletionTokens,
			CacheReadTokens: out.Usage.PromptTokensDetails.CachedTokens,
		},
	}, nil
}

func (c *Client) wireRequest(req llm.Request) chatRequest {
	out := chatRequest{Model: c.cfg.Model, MaxTokens: req.MaxTokens}
	if req.System != "" {
		out.Messages = append(out.Messages, wireMessage{Role: "system", Content: &req.System})
	}
	for _, m := range req.Messages {
		wm := wireMessage{Role: string(m.Role), ToolCallID: m.ToolCallID}
		if m.Content != "" || len(m.ToolCalls) == 0 {
			wm.Content = &m.Content
		}
		for _, tc := range m.ToolCalls {
			wm.ToolCalls = append(wm.ToolCalls, wireToolCall{
				ID: tc.ID, Type: "function", Function: wireFunction{Name: tc.Name, Arguments: tc.Arguments},
			})
		}
		out.Messages = append(out.Messages, wm)
	}
	for _, t := range req.Tools {
		out.Tools = append(out.Tools, wireTool{
			Type:     "function",
			Function: wireDef{Name: t.Name, Description: t.Description, Parameters: t.Schema},
		})
	}
	return out
}

// arguments accepts the JSON string that OpenAI sends and the bare object
// that some compatible servers send.
func arguments(raw jsontext.Value) string {
	switch {
	case len(raw) == 0, string(raw) == "null":
		return "{}"
	case raw[0] == '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil || s == "" {
			return "{}"
		}
		return s
	}
	return string(raw)
}
