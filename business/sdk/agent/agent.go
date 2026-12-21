// Package agent holds the parts of a tool-calling loop: agent definitions,
// the result envelope, caps, one model call with context compaction, and
// safe tool execution. The tools are registry actions. agentbus persists the
// loop and runs one turn per job.
package agent

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/foundation/llm"
	"github.com/serhii12/keelson/foundation/validate"
)

// Model is the port to a chat model. The adapters in foundation/llm satisfy it.
type Model interface {
	Chat(ctx context.Context, req llm.Request) (llm.Response, error)
}

// Status is the outcome of one tool call.
type Status string

// Tool call outcomes.
const (
	Success Status = "SUCCESS"
	Failed  Status = "FAILED"
)

// Result is the envelope the model reads after a tool call.
type Result struct {
	Status Status         `json:"status"`
	Data   jsontext.Value `json:"data"`
}

// Tool failure codes that come from the loop, not from an action.
const (
	CodeUnknownTool  action.Code = "unknown_tool"
	CodeTimeout      action.Code = "timeout"
	CodeDenied       action.Code = "approval_denied"
	CodeTooManyCalls action.Code = "too_many_calls"
)

// MaxResultTokens caps one tool result, so one call cannot fill the context.
// It is lower than the MCP cap because the run's whole history must fit the
// context budget. Both doors cut a page on an item boundary the same way.
const MaxResultTokens = 8000

// OK returns a SUCCESS result that carries data.
func OK(data jsontext.Value) Result { return Result{Status: Success, Data: data} }

type failure struct {
	Error  string               `json:"error"`
	Code   action.Code          `json:"code"`
	Hint   string               `json:"hint,omitzero"`
	Fields validate.FieldErrors `json:"fields,omitzero"`
}

// Fail returns a FAILED result with a code, a message and a hint for the model.
func Fail(code action.Code, message, hint string) Result {
	return failed(failure{Error: message, Code: code, Hint: hint})
}

// FromError turns an action error into a FAILED result. Other errors keep
// their detail out of the model's context.
func FromError(err error) Result {
	if e, ok := errors.AsType[*action.Error](err); ok && e.Code != action.Internal {
		return failed(failure{Error: e.Message, Code: e.Code, Hint: e.Hint, Fields: e.Fields})
	}
	return Fail(action.Internal, "the tool failed", "Try again later, or tell the user.")
}

func failed(f failure) Result {
	data, _ := json.Marshal(f) //nolint:errcheck // strings and a slice of string pairs always marshal
	return Result{Status: Failed, Data: data}
}

// Content is the tool message text.
func (r Result) Content() string {
	data, _ := json.Marshal(r) //nolint:errcheck // Data is always valid JSON from OK or Fail
	return string(data)
}

// ParseStatus reads the status from a tool message text.
func ParseStatus(content string) Status {
	var r Result
	if json.Unmarshal([]byte(content), &r) != nil || r.Status != Success {
		return Failed
	}
	return Success
}

// Definition is one agent: its prompt, the actions it may call and the most it may do.
type Definition struct {
	Name   string
	System string
	// Tools are action names from the registry.
	Tools []string
	// Scopes cap the agent. A tool is allowed only when the user and the agent both hold its scope.
	Scopes []string
}

// Allowed returns the tools the model may call for a user with userScopes.
func (d Definition) Allowed(reg *action.Registry, userScopes []string) []action.Entry {
	var out []action.Entry
	for _, name := range d.Tools {
		e, ok := reg.Lookup(name)
		if ok && e.Info.Serves(action.Agent) && slices.Contains(d.Scopes, e.Info.Scope) && slices.Contains(userScopes, e.Info.Scope) {
			out = append(out, e)
		}
	}
	return out
}

// Intersect returns the scopes that the user and the agent both hold.
func (d Definition) Intersect(userScopes []string) []string {
	var out []string
	for _, s := range d.Scopes {
		if slices.Contains(userScopes, s) {
			out = append(out, s)
		}
	}
	return out
}

// Lookup returns the tool called name from tools.
func Lookup(tools []action.Entry, name string) (action.Entry, bool) {
	i := slices.IndexFunc(tools, func(e action.Entry) bool { return e.Info.Name == name })
	if i < 0 {
		return action.Entry{}, false
	}
	return tools[i], true
}

// Caps bound one run.
type Caps struct {
	MaxTurns            int
	MaxToolCallsPerTurn int
	MaxOutputTokens     int
	ToolTimeout         time.Duration
	ContextBudget       int
	KeepTurns           int
}

// Ask makes one model call with tools. It compacts history to the context
// budget first and returns how many messages the compaction changed.
func Ask(ctx context.Context, m Model, system string, tools []action.Entry, history []llm.Message, caps Caps) (llm.Response, int, error) {
	msgs, changed := Compact(history, caps.ContextBudget, caps.KeepTurns)

	req := llm.Request{System: system, Messages: msgs, MaxTokens: caps.MaxOutputTokens}
	for _, t := range tools {
		req.Tools = append(req.Tools, llm.Tool{Name: t.Info.Name, Description: t.Info.Description, Schema: t.Info.Input})
	}

	resp, err := m.Chat(ctx, req)
	if err != nil {
		return llm.Response{}, changed, fmt.Errorf("agent: model: %w", err)
	}
	return resp, changed, nil
}

// ValidArgs reports whether args is a JSON object.
func ValidArgs(args string) bool {
	var obj map[string]jsontext.Value
	return json.Unmarshal([]byte(args), &obj) == nil
}

// Execute runs one tool call as c and always returns a result: an unknown
// tool, invalid arguments, a timeout, a panic or a huge result become a
// FAILED result for the model.
func Execute(ctx context.Context, tools []action.Entry, c action.Caller, call llm.ToolCall, timeout time.Duration) (res Result) {
	tool, ok := Lookup(tools, call.Name)
	if !ok {
		return Fail(CodeUnknownTool, "unknown tool: "+call.Name, "Call only the tools in your tool list.")
	}
	if !ValidArgs(call.Arguments) {
		return Fail(action.InvalidArgument, "the arguments are not a JSON object", "Send the arguments as one JSON object.")
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	defer func() {
		if r := recover(); r != nil {
			res = Fail(action.Internal, "the tool failed", "Try again later, or tell the user.")
		}
	}()

	data, _, err := tool.CallWithin(ctx, c, jsontext.Value(call.Arguments), MaxResultTokens)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Fail(CodeTimeout, "the tool timed out", "Ask for less data, or try again later.")
	case err != nil:
		return FromError(err)
	}
	return OK(data)
}
