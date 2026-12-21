// Package actionhttp runs registry actions behind HTTP routes. A route binds
// the request to the action's input and shapes the output. The action does
// the validation, the scope check and the work, as it does for every door.
package actionhttp

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/sdk/action"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/foundation/web"
)

// Caller builds the action caller from the verified principal and the
// request transaction.
func Caller(ctx context.Context) (action.Caller, error) {
	p, ok := auth.GetPrincipal(ctx)
	if !ok {
		return action.Caller{}, errs.Errorf(errs.Internal, "action route has no principal")
	}
	tx, err := mid.GetTx(ctx)
	if err != nil {
		return action.Caller{}, err
	}
	return action.Caller{
		TenantID: p.TenantID, UserID: p.UserID, Admin: p.Role.CanAdmin(), Scopes: p.Scopes, Actor: p.Actor(),
		IP: mid.GetClientIP(ctx), Features: mid.GetFeatures(ctx), Q: tx,
	}, nil
}

// Handler binds the request with bind, runs a, and shapes the output with respond.
func Handler[In, Out any](a *action.Action[In, Out], bind func(r *http.Request) (In, error), respond func(Out) web.Encoder) web.HandlerFunc {
	return func(ctx context.Context, r *http.Request) web.Encoder {
		// First, so every request names its action, even one that fails to bind.
		mid.AddEvent(ctx, attribute.String("app.action", a.Name))
		in, err := bind(r)
		if err != nil {
			return errs.From(err)
		}
		c, err := Caller(ctx)
		if err != nil {
			return errs.From(err)
		}
		// REST has no confirmation round trip, so an agent gets the call
		// only through a door where a person confirms or approves it.
		if c.Actor.Kind == actor.Agent && (a.Class.Hints().Destructive || a.Risk.NeedsApproval()) {
			e := errs.Errorf(errs.PermissionDenied, "An agent cannot run %s here without a person's approval.", a.Name)
			e.Hint = "Call " + a.Name + " over MCP so the user confirms it, or ask the user to do it in the app."
			return e
		}
		out, err := a.Do(ctx, c, in)
		if err != nil {
			return errs.From(err)
		}
		return respond(out)
	}
}

// Route returns the inventory entry for a, so tests can match routes to actions.
func Route[In, Out any](method, path string, access auth.Access, a *action.Action[In, Out]) web.Route {
	return web.Route{Method: method, Path: path, Access: access.Label(), Scope: a.Scope, Action: a.Name}
}
