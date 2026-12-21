package mid

import (
	"context"
	"net/http"

	"go.opentelemetry.io/otel/attribute"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/foundation/web"
)

// Authenticate verifies the credentials access allows and stores the
// Principal in the context.
func Authenticate(a *auth.Authenticator, access auth.Access) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			p, err := a.Authenticate(ctx, r, access)
			if err != nil {
				if HasBearer(r) {
					Deny(ctx, r, "auth.bearer", nil)
				}
				return errs.Wrap(errs.Unauthenticated, err, "Authentication required.")
			}
			return next(WithPrincipal(ctx, p), r)
		}
	}
}

// WithPrincipal stores p in ctx and adds who called to the wide event. Every
// door that authenticates calls it, so the wide event looks the same.
func WithPrincipal(ctx context.Context, p auth.Principal) context.Context {
	AddEvent(ctx,
		attribute.String("app.tenant_id", p.TenantID.String()),
		attribute.String("app.user_id", p.UserID.String()),
		attribute.String("app.auth.kind", string(p.Kind)),
		attribute.String("app.actor_kind", string(p.ActorKind)),
	)
	if p.ClientID != "" {
		AddEvent(ctx, attribute.String("app.client_id", p.ClientID))
	}
	return auth.WithPrincipal(ctx, p)
}

type featuresKey struct{}

// Features stores the feature flags that are on, so every door can pass
// them to the actions it runs.
func Features(on []string) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			return next(context.WithValue(ctx, featuresKey{}, on), r)
		}
	}
}

// GetFeatures returns the feature flags that are on.
func GetFeatures(ctx context.Context) []string {
	on, ok := ctx.Value(featuresKey{}).([]string)
	if !ok {
		return nil
	}
	return on
}

// Authorize requires scope. A missing scope is 403 because the caller is
// known, so hiding the route as 401 or 404 adds nothing.
func Authorize(scope string) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			p, ok := auth.GetPrincipal(ctx)
			if !ok || !p.HasScope(scope) {
				Deny(ctx, r, "auth.scope", &p)
				return errs.Errorf(errs.PermissionDenied, "The credential does not grant %s.", scope)
			}
			return next(ctx, r)
		}
	}
}
