// Package activityapp is the HTTP door and the action for the activity
// feed: what people, agents and services did in the tenant, read from the
// audit trail. A member sees their own events; a tenant admin sees all.
package activityapp

import (
	"context"
	"net/http"
	"strconv"
	"time"
	"uuid"

	"github.com/serhii12/keelson/app/sdk/actionhttp"
	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/auditbus/stores/auditdb"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/sdk/page"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/business/types/scope"
	"github.com/serhii12/keelson/foundation/web"
)

// ListActivity is the list input. Zero values take the defaults.
type ListActivity struct {
	Limit     int    `json:"limit,omitzero" schema:"minimum=1,maximum=100,default=20"`
	Cursor    string `json:"cursor,omitzero" schema:"maxLength=512" doc:"next_cursor from the previous page."`
	ActorKind string `json:"actor_kind,omitzero" schema:"enum=human|agent|service" doc:"Only events by this kind of actor."`
}

func (l ListActivity) parse() (page.Page, error) {
	var fe web.FieldErrors
	pg, err := page.ParseTime("", l.Cursor)
	if err != nil {
		fe.Add("cursor", err.Error())
	}
	switch {
	case l.Limit < 0 || l.Limit > page.MaxLimit:
		fe.Add("limit", "must be a number from 1 to 100")
	case l.Limit > 0:
		pg.Limit = l.Limit
	}
	switch actor.Kind(l.ActorKind) {
	case "", actor.Human, actor.Agent, actor.Service:
	default:
		fe.Add("actor_kind", "must be human, agent or service")
	}
	return pg, fe.Err()
}

// Validate checks every field.
func (l ListActivity) Validate() error {
	_, err := l.parse()
	return err
}

// Activity is one event. It leaves out the address, user agent and trace
// id that the audit row keeps for investigations.
type Activity struct {
	ID         string `json:"id"`
	ActorKind  string `json:"actor_kind" doc:"human, agent or service."`
	ClientID   string `json:"client_id,omitzero" doc:"The OAuth client of the agent."`
	Action     string `json:"action"`
	Outcome    string `json:"outcome"`
	Target     string `json:"target,omitzero" doc:"The id or name the action changed."`
	AgentRunID string `json:"agent_run_id,omitzero" doc:"The product agent run that acted."`
	At         string `json:"at"`
}

// ActivityPage is one page of events, newest first.
type ActivityPage struct {
	Items      []Activity `json:"items"`
	NextCursor string     `json:"next_cursor,omitempty" doc:"Send it as cursor to read the next page."`
	HasMore    bool       `json:"has_more"`
}

func toActivity(e auditbus.Entry) Activity {
	a := Activity{
		ID: e.ID.String(), ActorKind: string(e.Actor.Kind), ClientID: e.Actor.ClientID, Action: e.Action, Outcome: e.Outcome,
		Target: e.Subject, At: e.At.UTC().Format(time.RFC3339Nano),
	}
	if e.Actor.AgentRunID != uuid.Nil() {
		a.AgentRunID = e.Actor.AgentRunID.String()
	}
	return a
}

func listAction() *action.Action[ListActivity, ActivityPage] {
	return &action.Action[ListActivity, ActivityPage]{
		Name: "list_activity", Title: "List activity", Class: action.Read, Risk: action.Risk{Stakes: action.Low, Reversible: true},
		Scope: scope.ActivityRead,
		Description: "List what people, agents and services did in the tenant, newest first, with the target of each change. " +
			"Members see their own events; admins see all. Returns 20 per page.",
		Pattern: `See what agents changed: list_activity {"actor_kind":"agent","limit":10}`,
		Run:     listActivity,
	}
}

// Actions returns the activity actions for the registry.
func Actions() []action.Def { return []action.Def{listAction()} }

func listActivity(ctx context.Context, c action.Caller, in ListActivity) (ActivityPage, error) {
	pg, err := in.parse()
	if err != nil {
		return ActivityPage{}, err
	}
	f := auditbus.Filter{UserID: c.UserID, ActorKind: actor.Kind(in.ActorKind)}
	if c.Admin {
		f.UserID = uuid.Nil()
	}
	es, next, err := auditbus.New(auditdb.New(c.Q)).Query(ctx, c.TenantID, f, pg)
	if err != nil {
		return ActivityPage{}, err
	}
	out := ActivityPage{Items: make([]Activity, 0, len(es)), HasMore: next != nil}
	for _, e := range es {
		out.Items = append(out.Items, toActivity(e))
	}
	if next != nil {
		out.NextCursor = next.Encode()
	}
	return out, nil
}

// Config holds what the route needs.
type Config struct {
	Auth    *auth.Authenticator
	Pool    *sqldb.Pool
	Account *mid.Limiter
	Client  *mid.Limiter
}

// Routes registers GET /api/v1/activity, which runs list_activity.
func Routes(app *web.App, cfg Config) {
	a := listAction()
	access := auth.Session | auth.Bearer
	app.Handle(actionhttp.Route(http.MethodGet, "/api/v1/activity", access, a),
		actionhttp.Handler(a, bind, func(p ActivityPage) web.Encoder { return web.JSON{Value: p} }),
		mid.Authenticate(cfg.Auth, access),
		mid.Authorize(a.Scope),
		mid.RateLimit(cfg.Account, mid.ByAccount()),
		mid.RateLimit(cfg.Client, mid.ByClient()),
		mid.Transaction(cfg.Pool),
	)
}

func bind(r *http.Request) (ListActivity, error) {
	qs, fe, err := web.Query(r, "limit", "cursor", "actor_kind")
	if err != nil {
		return ListActivity{}, errs.Errorf(errs.InvalidArgument, "The query string is malformed.")
	}
	in := ListActivity{Cursor: qs.Get("cursor"), ActorKind: qs.Get("actor_kind")}
	if v := qs.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			fe.Add("limit", "must be a number from 1 to 100")
		}
		in.Limit = max(n, 0)
	}
	return in, fe.Err()
}
