// Package anthropic is a model adapter for the Anthropic Messages API, which
// Kronk also serves. It marks the system prompt and the tools for prompt caching.
package anthropic

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"net/http"
	"strings"

	"github.com/serhii12/keelson/foundation/llm"
	"github.com/serhii12/keelson/foundation/secret"
)

// DefaultBaseURL is the Anthropic API.
const DefaultBaseURL = "https://api.anthropic.com"

const apiVersion = "2023-06-01"

// Config configures a Client.
type Config struct {
	// BaseURL ends before /v1/messages.
	BaseURL string
	APIKey  secret.String
	Model   string
	Client  *http.Client
}

// Client calls POST {BaseURL}/v1/messages without streaming.
type Client struct {
	cfg Config
}

// New returns a Client.
func New(cfg Config) *Client {
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")
	if cfg.Client == nil {
		cfg.Client = http.DefaultClient
	}
	return &Client{cfg: cfg}
}

type cacheControl struct {
	Type string `json:"type"`
}

var ephemeral = &cacheControl{Type: "ephemeral"}

type messagesRequest struct {
	Model     string     `json:"model"`
	MaxTokens int        `json:"max_tokens"`
	System    []block    `json:"system,omitempty"`
	Tools     []wireTool `json:"tools,omitempty"`
	Messages  []wireTurn `json:"messages"`
}

type wireTool struct {
	Name         string         `json:"name"`
	Description  string         `json:"description"`
	InputSchema  jsontext.Value `json:"input_schema"`
	CacheControl *cacheControl  `json:"cache_control,omitempty"`
}

type wireTurn struct {
	Role    string  `json:"role"`
	Content []block `json:"content"`
}

type block struct {
	Type         string         `json:"type"`
	Text         string         `json:"text,omitempty"`
	ID           string         `json:"id,omitempty"`
	Name         string         `json:"name,omitempty"`
	Input        jsontext.Value `json:"input,omitzero"`
	ToolUseID    string         `json:"tool_use_id,omitempty"`
	Content      string         `json:"content,omitempty"`
	CacheControl *cacheControl  `json:"cache_control,omitempty"`
}

type messagesResponse struct {
	ID         string  `json:"id"`
	Model      string  `json:"model"`
	Content    []block `json:"content"`
	StopReason string  `json:"stop_reason"`
	Usage      struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

// Chat sends one chat call.
func (c *Client) Chat(ctx context.Context, req llm.Request) (resp llm.Response, err error) {
	ctx, span := llm.StartSpan(ctx, "anthropic", c.cfg.Model, c.cfg.BaseURL, req.MaxTokens)
	defer func() { span.End(resp, err) }()

	header := http.Header{}
	header.Set("x-api-key", c.cfg.APIKey.Reveal())
	header.Set("anthropic-version", apiVersion)

	var out messagesResponse
	if err := llm.PostJSON(ctx, c.cfg.Client, c.cfg.BaseURL+"/v1/messages", header, c.wireRequest(req), &out); err != nil {
		return llm.Response{}, err
	}

	msg := llm.Message{Role: llm.RoleAssistant}
	var text []string
	for _, b := range out.Content {
		switch b.Type {
		case "text":
			text = append(text, b.Text)
		case "tool_use":
			args := string(b.Input)
			if args == "" {
				args = "{}"
			}
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{ID: b.ID, Name: b.Name, Arguments: args})
		}
	}
	msg.Content = strings.Join(text, "")

	u := out.Usage
	return llm.Response{
		Message:    msg,
		StopReason: out.StopReason,
		Model:      out.Model,
		ID:         out.ID,
		Usage: llm.Usage{
			// The API counts cached tokens apart. gen_ai.usage.input_tokens includes them.
			InputTokens:      u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens,
			OutputTokens:     u.OutputTokens,
			CacheReadTokens:  u.CacheReadInputTokens,
			CacheWriteTokens: u.CacheCreationInputTokens,
		},
	}, nil
}

func (c *Client) wireRequest(req llm.Request) messagesRequest {
	out := messagesRequest{Model: c.cfg.Model, MaxTokens: req.MaxTokens}
	if req.System != "" {
		out.System = []block{{Type: "text", Text: req.System, CacheControl: ephemeral}}
	}
	for i, t := range req.Tools {
		wt := wireTool{Name: t.Name, Description: t.Description, InputSchema: t.Schema}
		if i == len(req.Tools)-1 {
			wt.CacheControl = ephemeral // one breakpoint on the last tool caches every tool
		}
		out.Tools = append(out.Tools, wt)
	}

	for _, m := range req.Messages {
		switch m.Role {
		case llm.RoleTool:
			b := block{Type: "tool_result", ToolUseID: m.ToolCallID, Content: m.Content}
			// Results of one turn go back in one user message.
			if n := len(out.Messages); n > 0 && out.Messages[n-1].Role == "user" && out.Messages[n-1].Content[0].Type == "tool_result" {
				out.Messages[n-1].Content = append(out.Messages[n-1].Content, b)
				continue
			}
			out.Messages = append(out.Messages, wireTurn{Role: "user", Content: []block{b}})
		case llm.RoleAssistant:
			var blocks []block
			if m.Content != "" {
				blocks = append(blocks, block{Type: "text", Text: m.Content})
			}
			for _, tc := range m.ToolCalls {
				blocks = append(blocks, block{Type: "tool_use", ID: tc.ID, Name: tc.Name, Input: input(tc.Arguments)})
			}
			out.Messages = append(out.Messages, wireTurn{Role: "assistant", Content: blocks})
		default:
			out.Messages = append(out.Messages, wireTurn{Role: "user", Content: []block{{Type: "text", Text: m.Content}}})
		}
	}
	return out
}

// input must be a JSON object, so arguments the model broke are sent as {}.
func input(args string) jsontext.Value {
	v := jsontext.Value(args)
	var obj map[string]jsontext.Value
	if json.Unmarshal(v, &obj) != nil {
		return jsontext.Value("{}")
	}
	return v
}
