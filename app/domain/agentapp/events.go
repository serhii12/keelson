package agentapp

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/stores/agentdb"
	"github.com/serhii12/keelson/business/sdk/agent"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/logger"
	"github.com/serhii12/keelson/foundation/web"
)

// Stream timing. A stream ends after streamFor; the browser reconnects
// with Last-Event-ID and resumes from the stored steps.
const (
	pollEvery      = time.Second
	keepAliveEvery = 15 * time.Second
	streamFor      = 5 * time.Minute
)

type snapshot struct {
	run       agentbus.Run
	msgs      []agentbus.Message
	approvals []agentbus.Approval
	lastSeq   int
	// tools maps a tool call id to the tool name, so a result event can name its tool.
	tools map[string]string
}

// events streams run events as server-sent events. Each connection starts
// with run.snapshot, the current state, so a client can resume without
// polling. Message events carry the message sequence number as their id,
// so Last-Event-ID resumes after the last stored step the client saw.
// Snapshot, approval and status events carry no id.
func (a *api) events(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)
	id, err := uuid.Parse(web.Param(r, "id"))
	if err != nil {
		return errs.Errorf(errs.NotFound, "Agent run not found.")
	}
	after, err := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	if err != nil || after < 0 {
		after = 0
	}
	v := viewer(p)
	if _, err := a.snapshot(ctx, p.TenantID, id, v, after); err != nil {
		if errors.Is(err, agentbus.ErrNotFound) {
			return errs.Errorf(errs.NotFound, "Agent run not found.")
		}
		return errs.Wrap(errs.Internal, err, "")
	}
	// The stream outlives the request check, so each poll checks the
	// credential again: a logout, an expiry or a lost membership ends it.
	still := func(ctx context.Context) bool {
		now, err := a.auth.Authenticate(ctx, r, a.access)
		return err == nil && now.UserID == p.UserID && now.TenantID == p.TenantID && now.Role == p.Role
	}
	return web.SSE{Stream: func(ctx context.Context, w *web.EventWriter) error {
		return a.stream(ctx, w, p.TenantID, id, v, after, still)
	}}
}

func (a *api) snapshot(ctx context.Context, tenantID, runID uuid.UUID, v agentbus.Viewer, after int) (snapshot, error) {
	var s snapshot
	err := sqldb.InTenantTx(ctx, a.pool, tenantID, func(tx sqldb.Tx) error {
		b := agentbus.New(agentdb.New(tx))
		var err error
		if s.run, err = b.QueryByID(ctx, tenantID, runID, v); err != nil {
			return err
		}
		msgs, err := b.Messages(ctx, tenantID, runID)
		if err != nil {
			return err
		}
		s.tools = map[string]string{}
		for _, m := range msgs {
			s.lastSeq = m.Seq
			for _, tc := range m.ToolCalls {
				s.tools[tc.ID] = tc.Name
			}
			if m.Seq > after {
				s.msgs = append(s.msgs, m)
			}
		}
		s.approvals, err = b.Approvals(ctx, tenantID, runID)
		return err
	})
	return s, err
}

func (a *api) stream(ctx context.Context, w *web.EventWriter, tenantID, runID uuid.UUID, v agentbus.Viewer, after int, still func(context.Context) bool) error {
	poll := time.NewTicker(pollEvery)
	defer poll.Stop()
	alive := time.NewTicker(keepAliveEvery)
	defer alive.Stop()
	end := time.After(streamFor)

	sent := map[uuid.UUID]bool{}
	first, serr := a.snapshot(ctx, tenantID, runID, v, after)
	if serr != nil {
		return quiet(ctx, serr)
	}
	state := snapshotEvent{
		Status: string(first.run.Status), Turns: first.run.Turns, ErrorCode: first.run.ErrorCode,
		Usage: toAppRun(first.run).Usage, LastSeq: first.lastSeq, PendingApprovals: []Approval{},
	}
	for _, ap := range first.approvals {
		if ap.Status == agentbus.ApprovalPending {
			sent[ap.ID] = true
			state.PendingApprovals = append(state.PendingApprovals, toAppApproval(ap, a.actions))
		}
	}
	if err := send(w, "", "run.snapshot", state); err != nil {
		return quiet(ctx, err)
	}
	status := first.run.Status

	s := first
	for {
		for _, m := range s.msgs {
			if err := sendMessage(w, m, s.tools); err != nil {
				return quiet(ctx, err)
			}
			after = m.Seq
		}
		for _, ap := range s.approvals {
			if ap.Status != agentbus.ApprovalPending || sent[ap.ID] {
				continue
			}
			sent[ap.ID] = true
			if err := send(w, "", "approval.requested", toAppApproval(ap, a.actions)); err != nil {
				return quiet(ctx, err)
			}
		}
		if s.run.Status != status {
			status = s.run.Status
			if err := send(w, "", "run.status", statusEvent{Status: string(status), Turns: s.run.Turns}); err != nil {
				return quiet(ctx, err)
			}
		}
		if status.Finished() {
			return quiet(ctx, send(w, "", "run.finished", finishedEvent{
				Status: string(status), Turns: s.run.Turns, ErrorCode: s.run.ErrorCode, Usage: toAppRun(s.run).Usage,
			}))
		}

		select {
		case <-ctx.Done():
			return nil
		case <-end:
			return nil
		case <-alive.C:
			if err := w.KeepAlive(); err != nil {
				return quiet(ctx, err)
			}
		case <-poll.C:
		}
		if !still(ctx) {
			return nil
		}
		if s, serr = a.snapshot(ctx, tenantID, runID, v, after); serr != nil {
			return quiet(ctx, serr)
		}
	}
}

// sendMessage turns one stored message into one event: the input starts a
// step, an assistant message calls tools or answers, and a tool message is a result.
// Arguments go through the log redaction, because a stream is read like a log.
func sendMessage(w *web.EventWriter, m agentbus.Message, tools map[string]string) error {
	id := strconv.Itoa(m.Seq)
	ev := stepEvent{Seq: m.Seq}
	switch m.Role {
	case agentbus.RoleUser:
		return send(w, id, "step.started", ev)
	case agentbus.RoleAssistant:
		if len(m.ToolCalls) == 0 {
			return send(w, id, "step.answered", ev)
		}
		for _, tc := range m.ToolCalls {
			ev.Calls = append(ev.Calls, toolCall{CallID: tc.ID, Tool: tc.Name, Arguments: logger.RedactJSON(jsontext.Value(tc.Arguments))})
		}
		return send(w, id, "tool.called", ev)
	case agentbus.RoleTool:
	}
	ev.CallID, ev.Tool = m.ToolCallID, tools[m.ToolCallID]
	ev.Status, ev.Summary = resultSummary(m.Content)
	return send(w, id, "tool.result", ev)
}

// resultSummary says what a tool returned without its data, which can be large.
func resultSummary(content string) (string, string) {
	var r struct {
		Status agent.Status `json:"status"`
		Data   struct {
			Error string           `json:"error"`
			Code  string           `json:"code"`
			Items []jsontext.Value `json:"items"`
		} `json:"data"`
	}
	if json.Unmarshal([]byte(content), &r) != nil {
		return string(agent.Failed), "unreadable result"
	}
	switch {
	case r.Status != agent.Success:
		return string(agent.Failed), r.Data.Code + ": " + r.Data.Error
	case r.Data.Items != nil:
		return string(agent.Success), strconv.Itoa(len(r.Data.Items)) + " items"
	}
	return string(agent.Success), "done"
}

type stepEvent struct {
	Seq     int        `json:"seq"`
	Calls   []toolCall `json:"calls,omitzero"`
	CallID  string     `json:"call_id,omitzero"`
	Tool    string     `json:"tool,omitzero"`
	Status  string     `json:"status,omitzero"`
	Summary string     `json:"summary,omitzero"`
}

type toolCall struct {
	CallID    string         `json:"call_id"`
	Tool      string         `json:"tool"`
	Arguments jsontext.Value `json:"arguments"`
}

type statusEvent struct {
	Status string `json:"status"`
	Turns  int    `json:"turns"`
}

type finishedEvent struct {
	Status    string `json:"status"`
	Turns     int    `json:"turns"`
	ErrorCode string `json:"error_code,omitzero"`
	Usage     Usage  `json:"usage"`
}

type snapshotEvent struct {
	Status           string     `json:"status"`
	Turns            int        `json:"turns"`
	ErrorCode        string     `json:"error_code,omitzero"`
	Usage            Usage      `json:"usage"`
	LastSeq          int        `json:"last_seq"`
	PendingApprovals []Approval `json:"pending_approvals"`
}

func send[T any](w *web.EventWriter, id, event string, v T) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return w.Send(id, event, data)
}

// quiet drops the error of a stream whose client went away.
func quiet(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	return err
}
