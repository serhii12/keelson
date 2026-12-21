// Package agentapp is the HTTP layer for agent runs. A run starts here and
// runs in the job worker. The tenant always comes from the verified principal.
package agentapp

import (
	"context"
	"errors"
	"net/http"
	"time"
	"uuid"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/domain/agentbus"
	"github.com/serhii12/keelson/business/domain/agentbus/stores/agentdb"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/domain/webhookbus"
	"github.com/serhii12/keelson/business/domain/webhookbus/stores/webhookdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

type api struct {
	auth      *auth.Authenticator
	access    auth.Access
	maxActive int
	agents    []string
	actions   *action.Registry
	pool      *sqldb.Pool
}

func bus(ctx context.Context) (*agentbus.Business, error) {
	tx, err := mid.GetTx(ctx)
	if err != nil {
		return nil, err
	}
	return agentbus.New(agentdb.New(tx)), nil
}

func (a *api) create(ctx context.Context, r *http.Request) web.Encoder {
	if len(a.agents) == 0 {
		return errs.Disabled("agent runs")
	}
	p := mustPrincipal(ctx)

	var in NewAgentRun
	if err := web.Decode(r, &in); err != nil {
		return errs.From(err)
	}
	if err := in.validate(a.agents); err != nil {
		return errs.From(err)
	}

	b, err := bus(ctx)
	if err != nil {
		return errs.From(err)
	}
	run, err := b.Start(ctx, agentbus.NewRun{
		TenantID: p.TenantID, UserID: p.UserID, Agent: in.Agent, Input: in.Input, Scopes: p.Scopes, ClientID: p.ClientID,
		Context: in.context(), MaxActive: a.maxActive,
	})
	if errors.Is(err, agentbus.ErrTooMany) {
		e := errs.Errorf(errs.TooManyRequests, "Your workspace has %d agent runs queued or running.", a.maxActive)
		e.Hint = "Wait for a run to finish, or cancel one, then start again."
		e.RetryAfter = 10 * time.Second
		return e
	}
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}

	mid.AddEvent(ctx, attribute.String("app.event", "agent_run.started"), attribute.String("app.agent.run_id", run.ID.String()))
	h := http.Header{"Location": {"/api/v1/agent-runs/" + run.ID.String()}}
	return web.JSON{Status: http.StatusAccepted, Value: toAppRun(run), Header: h}
}

var queryParams = []string{"limit", "cursor"}

func (a *api) query(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)
	qs, fe, err := web.Query(r, queryParams...)
	if err != nil {
		return errs.Errorf(errs.InvalidArgument, "The query string is malformed.")
	}
	pg, err := page.ParseTime(qs.Get("limit"), qs.Get("cursor"))
	switch {
	case errors.Is(err, page.ErrCursor):
		fe.Add("cursor", err.Error())
	case err != nil:
		fe.Add("limit", err.Error())
	}
	if len(fe) > 0 {
		return errs.InvalidFields(fe)
	}

	b, err := bus(ctx)
	if err != nil {
		return errs.From(err)
	}
	runs, next, err := b.Query(ctx, p.TenantID, viewer(p), pg)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	out := AgentRunPage{Items: make([]AgentRun, 0, len(runs)), HasMore: next != nil}
	for _, run := range runs {
		out.Items = append(out.Items, toAppRun(run))
	}
	if next != nil {
		out.NextCursor = next.Encode()
	}
	return out
}

func (a *api) queryByID(ctx context.Context, r *http.Request) web.Encoder {
	id, b, err := a.target(ctx, r)
	if err != nil {
		return errs.From(err)
	}
	return a.detail(ctx, b, id)
}

func (a *api) decide(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)

	var in Decision
	if err := web.Decode(r, &in); err != nil {
		return errs.From(err)
	}
	id, b, err := a.target(ctx, r)
	if err != nil {
		return errs.From(err)
	}
	approvalID, err := uuid.Parse(in.ApprovalID)
	if err != nil {
		return errs.Errorf(errs.NotFound, "Approval not found.")
	}

	kind := actor.Agent
	if p.IsPerson() {
		kind = actor.Human
	}
	_, err = b.Decide(ctx, p.TenantID, id, approvalID, agentbus.Decider{Viewer: viewer(p), Kind: kind}, *in.Approved)
	switch {
	case errors.Is(err, agentbus.ErrNotHuman):
		e := errs.Errorf(errs.PermissionDenied, "Only a person can approve or deny a tool call.")
		e.Hint = "Ask the user to decide in the app, signed in as themselves."
		return e
	case errors.Is(err, agentbus.ErrNotOwner):
		e := errs.Errorf(errs.PermissionDenied, "Only the person who started the run can approve or deny its tool calls.")
		e.Hint = "Ask that person to decide, or cancel the run."
		return e
	case errors.Is(err, agentbus.ErrNotFound):
		return errs.Errorf(errs.NotFound, "Approval not found.")
	case errors.Is(err, agentbus.ErrNotWaiting), errors.Is(err, agentbus.ErrDecided):
		return errs.Errorf(errs.Conflict, "The run is not waiting for this approval.")
	case err != nil:
		return errs.Wrap(errs.Internal, err, "")
	}

	outcome := "denied"
	if *in.Approved {
		outcome = "approved"
	}
	if err := record(ctx, p, "agent.approval", outcome, id.String()); err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	mid.AddEvent(ctx, attribute.String("app.event", "agent_run.approval_"+outcome))
	return a.detail(ctx, b, id)
}

func (a *api) cancel(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)
	id, b, err := a.target(ctx, r)
	if err != nil {
		return errs.From(err)
	}
	run, err := b.Cancel(ctx, p.TenantID, id, viewer(p))
	switch {
	case errors.Is(err, agentbus.ErrNotFound):
		return errs.Errorf(errs.NotFound, "Agent run not found.")
	case errors.Is(err, agentbus.ErrFinished):
		return errs.Errorf(errs.Conflict, "The run has already finished.")
	case err != nil:
		return errs.Wrap(errs.Internal, err, "")
	}
	if rerr := record(ctx, p, "agent.cancel", "success", id.String()); rerr != nil {
		return errs.Wrap(errs.Internal, rerr, "")
	}
	tx, err := mid.GetTx(ctx)
	if err != nil {
		return errs.From(err)
	}
	if err := webhookbus.Publish(ctx, webhookdb.New(tx), p.TenantID, webhookbus.RunFinished, agentbus.FinishedEvent(run)); err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	mid.AddEvent(ctx, attribute.String("app.event", "agent_run.canceled"))
	return a.detail(ctx, b, id)
}

// target gives the same 404 for a malformed id, an id in another tenant,
// another member's run and a missing id.
func (a *api) target(ctx context.Context, r *http.Request) (uuid.UUID, *agentbus.Business, error) {
	p := mustPrincipal(ctx)
	notFound := errs.Errorf(errs.NotFound, "Agent run not found.")

	id, err := uuid.Parse(web.Param(r, "id"))
	if err != nil {
		return uuid.Nil(), nil, notFound
	}
	b, err := bus(ctx)
	if err != nil {
		return uuid.Nil(), nil, err
	}
	_, err = b.QueryByID(ctx, p.TenantID, id, viewer(p))
	switch {
	case errors.Is(err, agentbus.ErrNotFound):
		return uuid.Nil(), nil, notFound
	case err != nil:
		return uuid.Nil(), nil, errs.Wrap(errs.Internal, err, "")
	}
	return id, b, nil
}

func (a *api) detail(ctx context.Context, b *agentbus.Business, id uuid.UUID) web.Encoder {
	p := mustPrincipal(ctx)
	run, err := b.QueryByID(ctx, p.TenantID, id, viewer(p))
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	msgs, err := b.Messages(ctx, p.TenantID, id)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	as, err := b.Approvals(ctx, p.TenantID, id)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	return toAppDetail(run, msgs, as, a.actions)
}

func record(ctx context.Context, p auth.Principal, action, outcome, subject string) error {
	tx, err := mid.GetTx(ctx)
	if err != nil {
		return err
	}
	return auditbus.New(auditdb.New(tx)).Record(ctx, auditbus.Event{
		TenantID: p.TenantID, UserID: p.UserID, Actor: p.Actor(), Action: action, Outcome: outcome, Subject: subject,
		IP: mid.GetClientIP(ctx), TraceID: otel.TraceID(ctx),
	})
}

func viewer(p auth.Principal) agentbus.Viewer {
	return agentbus.Viewer{UserID: p.UserID, Admin: p.Role.CanAdmin()}
}

// mustPrincipal is only used on routes that run Authenticate.
func mustPrincipal(ctx context.Context) auth.Principal {
	p, _ := auth.GetPrincipal(ctx)
	return p
}
