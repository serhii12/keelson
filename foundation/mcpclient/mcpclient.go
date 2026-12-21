// Package mcpclient calls a remote MCP server over the stateless 2026-07-28
// Streamable HTTP transport with JSON responses. The operator CLI uses it,
// so the CLI reaches every action through the same door as an agent.
package mcpclient

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/serhii12/keelson/foundation/web"
)

// Version is the protocol version the client speaks.
const Version = "2026-07-28"

const metaKey = "io.modelcontextprotocol/"

// Client calls one MCP endpoint with one bearer token.
type Client struct {
	// URL is the endpoint, for example https://app.example.com/mcp.
	URL   string
	Token string
	HTTP  *http.Client
}

// Tool is one entry of tools/list.
type Tool struct {
	Name         string         `json:"name"`
	Title        string         `json:"title"`
	Description  string         `json:"description"`
	InputSchema  jsontext.Value `json:"inputSchema"`
	OutputSchema jsontext.Value `json:"outputSchema"`
	Annotations  Annotations    `json:"annotations"`
}

// Annotations are the four tool hints.
type Annotations struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

// CallOptions change one tools/call.
type CallOptions struct {
	// Confirm accepts the server's confirmation request. Without it a call
	// that needs confirmation fails with ConfirmationRequired.
	Confirm bool
	// DryRun asks the server to check the call without running it.
	DryRun bool
	// IdempotencyKey makes a repeated write return the first result.
	IdempotencyKey string
}

// ToolError is a failure with a stable code and a hint that names the next step.
type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint"`
	// Status is the HTTP status when the transport failed, else 0.
	Status int `json:"-"`
}

func (e *ToolError) Error() string { return e.Code + ": " + e.Message }

// ConfirmationRequired is the code of a call that needs Confirm.
const ConfirmationRequired = "confirmation_required"

// Tools returns the tools the token can see. toolsets is a comma-separated
// list; empty means the server default.
func (c Client) Tools(ctx context.Context, toolsets string) ([]Tool, error) {
	url := c.URL
	if toolsets != "" {
		url += "?toolsets=" + toolsets
	}
	data, err := c.rpc(ctx, url, "tools/list", "", map[string]jsontext.Value{}, false, "")
	if err != nil {
		return nil, err
	}
	var res struct {
		Tools []Tool `json:"tools"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return nil, fmt.Errorf("mcpclient: tools/list: %w", err)
	}
	return res.Tools, nil
}

// Call runs a tool and returns its structured result.
func (c Client) Call(ctx context.Context, name string, args jsontext.Value, o CallOptions) (jsontext.Value, error) {
	if len(args) == 0 {
		args = jsontext.Value("{}")
	}
	params := map[string]jsontext.Value{"name": quote(name), "arguments": args}
	res, err := c.call(ctx, name, params, o)
	if err != nil {
		return nil, err
	}
	if res.ResultType == "input_required" {
		msg := "The server asks for confirmation."
		if req, ok := res.InputRequests["confirm"]; ok {
			msg = req.Params.Message
		}
		if !o.Confirm {
			return nil, &ToolError{Code: ConfirmationRequired, Message: msg, Hint: "Run the same command again with --yes to confirm."}
		}
		params["requestState"] = quote(res.RequestState)
		params["inputResponses"] = jsontext.Value(`{"confirm":{"action":"accept","content":{"confirm":true}}}`)
		if res, err = c.call(ctx, name, params, o); err != nil {
			return nil, err
		}
	}
	if res.IsError {
		te := &ToolError{Code: "internal", Message: "The tool failed.", Hint: "Retry later."}
		if len(res.Content) > 1 {
			if err := json.Unmarshal([]byte(res.Content[1].Text), te); err != nil {
				return nil, fmt.Errorf("mcpclient: tool error: %w", err)
			}
		}
		return nil, te
	}
	return res.StructuredContent, nil
}

type callResult struct {
	ResultType        string         `json:"resultType"`
	IsError           bool           `json:"isError"`
	StructuredContent jsontext.Value `json:"structuredContent"`
	Content           []struct {
		Text string `json:"text"`
	} `json:"content"`
	InputRequests map[string]struct {
		Params struct {
			Message string `json:"message"`
		} `json:"params"`
	} `json:"inputRequests"`
	RequestState string `json:"requestState"`
}

func (c Client) call(ctx context.Context, name string, params map[string]jsontext.Value, o CallOptions) (callResult, error) {
	var res callResult
	data, err := c.rpc(ctx, c.URL, "tools/call", name, params, o.DryRun, o.IdempotencyKey)
	if err != nil {
		return res, err
	}
	if err := json.Unmarshal(data, &res); err != nil {
		return res, fmt.Errorf("mcpclient: tools/call: %w", err)
	}
	return res, nil
}

// DryRunMeta is the params._meta key that asks the server to check a call
// without running it.
const DryRunMeta = "dryRun"

func (c Client) rpc(ctx context.Context, url, method, name string, params map[string]jsontext.Value, dryRun bool, key string) (jsontext.Value, error) {
	meta := `{"` + metaKey + `protocolVersion":"` + Version + `","` + metaKey + `clientCapabilities":{"elicitation":{}}`
	if dryRun {
		meta += `,"` + DryRunMeta + `":true`
	}
	params["_meta"] = jsontext.Value(meta + "}")
	body, err := json.Marshal(struct {
		JSONRPC string                    `json:"jsonrpc"`
		ID      int                       `json:"id"`
		Method  string                    `json:"method"`
		Params  map[string]jsontext.Value `json:"params"`
	}{"2.0", 1, method, params})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	h := req.Header
	h.Set("Content-Type", "application/json")
	h.Set("Accept", "application/json, text/event-stream")
	h.Set("Authorization", "Bearer "+c.Token)
	h.Set("MCP-Protocol-Version", Version)
	h.Set("Mcp-Method", method)
	if name != "" {
		h.Set("Mcp-Name", name)
	}
	if key != "" {
		h.Set("Idempotency-Key", key)
	}
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, &ToolError{Code: "unavailable", Message: "The server did not answer: " + err.Error(), Hint: "Check APP_URL and that the app is running."}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, err
	}

	var reply struct {
		Result jsontext.Value `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(data, &reply); err != nil {
		return nil, transportError(resp.StatusCode, "The server did not answer with JSON-RPC.")
	}
	if reply.Error != nil {
		return nil, transportError(resp.StatusCode, reply.Error.Message)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, transportError(resp.StatusCode, "Unexpected status "+resp.Status+".")
	}
	return reply.Result, nil
}

// transportError maps an HTTP failure to the code that the server's problem
// body uses for the same status, with a hint for a CLI user.
func transportError(status int, msg string) error {
	code := web.ProblemCode(status)
	hint := map[int]string{
		http.StatusUnauthorized:    "Set APP_TOKEN to an access token whose audience is the MCP endpoint URL.",
		http.StatusForbidden:       "Use a token that holds a scope this server uses.",
		http.StatusNotFound:        "Check APP_URL; the MCP endpoint is at /mcp.",
		http.StatusTooManyRequests: "Wait, then call again.",
	}[status]
	if status == http.StatusOK && strings.HasPrefix(msg, "Unknown tool") {
		code, hint = "not_found", "Run app actions --remote to list the tools that this token can call."
	}
	if hint == "" {
		hint = "Fix the request, then call again."
		if status >= 500 {
			hint = "Retry later."
		}
	}
	return &ToolError{Code: code, Message: msg, Hint: hint, Status: status}
}

func quote(s string) jsontext.Value {
	v, err := json.Marshal(s)
	if err != nil {
		return jsontext.Value(`""`)
	}
	return v
}

// AsToolError returns err as a *ToolError when it is one.
func AsToolError(err error) (*ToolError, bool) { return errors.AsType[*ToolError](err) }
