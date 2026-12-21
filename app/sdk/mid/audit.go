package mid

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/web"
)

// Auditor records denied requests on its own connection, so the row stays
// when the request's transaction rolls back. A bucket per client IP keeps
// a flood of bad tokens out of the audit table.
type Auditor struct {
	audit   *auditbus.Business
	log     *slog.Logger
	limiter *Limiter
}

// NewAuditor returns an Auditor that writes at most a burst of 5 denials per
// action and client IP, then one every 10 seconds. The action is in the key,
// so a flood of bad tokens cannot hide a scope denial.
func NewAuditor(audit *auditbus.Business, log *slog.Logger) *Auditor {
	return &Auditor{audit: audit, log: log, limiter: NewLimiter(0.1, 5)}
}

type auditorKey struct{}

type clientIPKey struct{}

// Audit stores the auditor and the client IP in the context, so the
// middleware and the doors below record denials and actions with the IP.
func Audit(a *Auditor, ip IPSource) web.MidFunc {
	return func(next web.HandlerFunc) web.HandlerFunc {
		return func(ctx context.Context, r *http.Request) web.Encoder {
			ctx = context.WithValue(ctx, auditorKey{}, a)
			ctx = context.WithValue(ctx, clientIPKey{}, ip.ClientIP(r))
			return next(ctx, r)
		}
	}
}

// GetClientIP returns the client IP that Audit stored, or "".
func GetClientIP(ctx context.Context) string {
	ip, ok := ctx.Value(clientIPKey{}).(string)
	if !ok {
		return ""
	}
	return ip
}

// Deny records a denied request as action with outcome denied. p is nil
// when the caller is unknown. It never records the credential.
func Deny(ctx context.Context, r *http.Request, action string, p *auth.Principal) {
	a, ok := ctx.Value(auditorKey{}).(*Auditor)
	if !ok {
		return
	}
	ip := GetClientIP(ctx)
	if allowed, _ := a.limiter.Allow(action + ":" + ip); !allowed {
		return
	}
	e := auditbus.Event{Action: action, Outcome: "denied", IP: ip, UserAgent: r.UserAgent(), TraceID: otel.TraceID(ctx)}
	if p != nil {
		e.TenantID, e.UserID, e.Actor = p.TenantID, p.UserID, p.Actor()
	}
	if err := a.audit.Record(context.WithoutCancel(ctx), e); err != nil {
		a.log.ErrorContext(ctx, "audit denial", "err", err)
	}
}

// HasBearer reports whether r carries a bearer token. Only those failures
// are audited: an expired browser session is routine.
func HasBearer(r *http.Request) bool {
	return r.Header.Get("Authorization") != ""
}
