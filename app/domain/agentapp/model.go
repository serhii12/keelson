package agentapp

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"slices"
	"time"
	"unicode/utf8"
	"uuid"

	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/agent"
	"github.com/serhii12/keelson/foundation/web"
)

// MaxInput is the longest run input in characters. api/openapi.json must match it.
const MaxInput = 4000

// Usage is the token count and model cost of a run.
type Usage struct {
	InputTokens     int   `json:"input_tokens"`
	OutputTokens    int   `json:"output_tokens"`
	CacheReadTokens int   `json:"cache_read_tokens"`
	CostMicros      int64 `json:"cost_micros"`
}

// AgentRun is the list item of a run.
type AgentRun struct {
	ID        string `json:"id"`
	Agent     string `json:"agent"`
	Status    string `json:"status"`
	Input     string `json:"input"`
	Output    string `json:"output"`
	Error     string `json:"error"`
	ErrorCode string `json:"error_code"`
	Turns     int    `json:"turns"`
	Usage     Usage  `json:"usage"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

// Encode implements web.Encoder.
func (r AgentRun) Encode() ([]byte, string, error) {
	data, err := json.Marshal(r)
	return data, web.JSONContentType, err
}

func toAppRun(r agentbus.Run) AgentRun {
	return AgentRun{
		ID: r.ID.String(), Agent: r.Agent, Status: string(r.Status), Input: r.Input, Output: r.Output, Error: r.Error,
		ErrorCode: r.ErrorCode,
		Turns:     r.Turns,
		Usage: Usage{
			InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens, CacheReadTokens: r.Usage.CacheReadTokens,
			CostMicros: r.CostMicros,
		},
		CreatedAt: r.CreatedAt.UTC().Format(time.RFC3339Nano),
		UpdatedAt: r.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

// AgentRunPage is one page of runs.
type AgentRunPage struct {
	Items      []AgentRun `json:"items"`
	NextCursor string     `json:"next_cursor,omitempty"`
	HasMore    bool       `json:"has_more"`
}

// Encode implements web.Encoder.
func (p AgentRunPage) Encode() ([]byte, string, error) {
	data, err := json.Marshal(p)
	return data, web.JSONContentType, err
}

// Step is one entry of the run history without its content.
type Step struct {
	Seq    int    `json:"seq"`
	Kind   string `json:"kind"`
	CallID string `json:"call_id,omitempty"`
	Tool   string `json:"tool,omitempty"`
	Status string `json:"status,omitempty"`
}

// Approval is a tool call that waits for a person. Title, summary and risk
// come from the action in the registry.
type Approval struct {
	ID        string         `json:"id"`
	Tool      string         `json:"tool"`
	Title     string         `json:"title"`
	Summary   string         `json:"summary"`
	Risk      Risk           `json:"risk"`
	Arguments jsontext.Value `json:"arguments"`
	Status    string         `json:"status"`
}

// Risk is how much harm one call can do and whether it can be undone.
type Risk struct {
	Stakes     string `json:"stakes"`
	Reversible bool   `json:"reversible"`
}

func toAppApproval(a agentbus.Approval, reg *action.Registry) Approval {
	out := Approval{
		ID: a.ID.String(), Tool: a.Tool, Title: a.Tool, Arguments: a.Arguments, Status: string(a.Status),
		Risk: Risk{Stakes: string(action.High), Reversible: false},
	}
	// A tool removed since the call keeps the strictest risk, so the card never understates it.
	if e, ok := reg.Lookup(a.Tool); ok {
		out.Title, out.Summary = e.Info.Title, e.Info.Summary
		out.Risk = Risk{Stakes: string(e.Info.Risk.Stakes), Reversible: e.Info.Risk.Reversible}
	}
	return out
}

// AgentRunDetail is a run with its steps and approvals.
type AgentRunDetail struct {
	ID        string     `json:"id"`
	Agent     string     `json:"agent"`
	Status    string     `json:"status"`
	Input     string     `json:"input"`
	Output    string     `json:"output"`
	Error     string     `json:"error"`
	ErrorCode string     `json:"error_code"`
	Turns     int        `json:"turns"`
	Usage     Usage      `json:"usage"`
	CreatedAt string     `json:"created_at"`
	UpdatedAt string     `json:"updated_at"`
	Steps     []Step     `json:"steps"`
	Approvals []Approval `json:"approvals"`
}

// Encode implements web.Encoder.
func (d AgentRunDetail) Encode() ([]byte, string, error) {
	data, err := json.Marshal(d)
	return data, web.JSONContentType, err
}

func toAppDetail(r agentbus.Run, msgs []agentbus.Message, as []agentbus.Approval, reg *action.Registry) AgentRunDetail {
	s := toAppRun(r)
	d := AgentRunDetail{
		ID: s.ID, Agent: s.Agent, Status: s.Status, Input: s.Input, Output: s.Output, Error: s.Error,
		ErrorCode: s.ErrorCode, Turns: s.Turns, Usage: s.Usage, CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
		Steps: steps(msgs), Approvals: make([]Approval, 0, len(as)),
	}
	for _, a := range as {
		d.Approvals = append(d.Approvals, toAppApproval(a, reg))
	}
	return d
}

// steps leaves out message content, because tool results can be large.
func steps(msgs []agentbus.Message) []Step {
	results := map[string]string{}
	for _, m := range msgs {
		if m.Role == agentbus.RoleTool {
			results[m.ToolCallID] = string(agent.ParseStatus(m.Content))
		}
	}

	out := []Step{}
	for _, m := range msgs {
		switch m.Role {
		case agentbus.RoleUser:
			out = append(out, Step{Seq: m.Seq, Kind: "input"})
		case agentbus.RoleAssistant:
			for _, tc := range m.ToolCalls {
				status, ok := results[tc.ID]
				if !ok {
					status = "pending"
				}
				out = append(out, Step{Seq: m.Seq, Kind: "tool_call", CallID: tc.ID, Tool: tc.Name, Status: status})
			}
			if m.Content != "" && len(m.ToolCalls) == 0 {
				out = append(out, Step{Seq: m.Seq, Kind: "answer"})
			}
		case agentbus.RoleTool:
		}
	}
	return out
}

// NewAgentRun is the start request.
type NewAgentRun struct {
	Agent   string      `json:"agent"`
	Input   string      `json:"input"`
	Context *RunContext `json:"context"`
}

// RunContext is the screen the person had open. The model reads it as a
// hint; it never grants a tool or a scope.
type RunContext struct {
	View        string   `json:"view"`
	Q           string   `json:"q"`
	Sort        string   `json:"sort"`
	SelectedIDs []string `json:"selected_ids"`
}

// Context bounds. api/openapi.json must match them.
const (
	MaxContextQuery    = 120
	MaxContextSelected = 20
)

var (
	contextViews = []string{"projects", "project", "agent_runs", "agent_run"}
	contextSorts = []string{"", "created_at", "-created_at", "name", "-name"}
)

func (n NewAgentRun) validate(agents []string) error {
	var fe web.FieldErrors
	if !slices.Contains(agents, n.Agent) {
		fe.Add("agent", "is not a known agent")
	}
	if c := utf8.RuneCountInString(n.Input); c == 0 || c > MaxInput {
		fe.Add("input", "must be 1 to 4000 characters")
	}
	if c := n.Context; c != nil {
		if !slices.Contains(contextViews, c.View) {
			fe.Add("context.view", "must be one of projects, project, agent_runs, agent_run")
		}
		if utf8.RuneCountInString(c.Q) > MaxContextQuery {
			fe.Add("context.q", "must be at most 120 characters")
		}
		if !slices.Contains(contextSorts, c.Sort) {
			fe.Add("context.sort", "must be one of created_at, -created_at, name, -name")
		}
		if len(c.SelectedIDs) > MaxContextSelected {
			fe.Add("context.selected_ids", "must hold at most 20 ids")
		}
		for _, id := range c.SelectedIDs {
			if _, err := uuid.Parse(id); err != nil {
				fe.Add("context.selected_ids", "must hold only ids")
				break
			}
		}
	}
	return fe.Err()
}

func (n NewAgentRun) context() agentbus.Context {
	if n.Context == nil {
		return agentbus.Context{}
	}
	return agentbus.Context{View: n.Context.View, Query: n.Context.Q, Sort: n.Context.Sort, SelectedIDs: n.Context.SelectedIDs}
}

// Decision approves or denies one pending tool call.
type Decision struct {
	ApprovalID string `json:"approval_id"`
	Approved   *bool  `json:"approved"`
}

// Validate checks every field.
func (d Decision) Validate() error {
	var fe web.FieldErrors
	if d.ApprovalID == "" {
		fe.Add("approval_id", "is required")
	}
	if d.Approved == nil {
		fe.Add("approved", "is required")
	}
	return fe.Err()
}
