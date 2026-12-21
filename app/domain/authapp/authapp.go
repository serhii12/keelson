// Package authapp is the backend-for-frontend browser sign-in. It runs the
// OIDC code flow with PKCE and gives the browser only an opaque session cookie.
package authapp

import (
	"context"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"
	"go.opentelemetry.io/otel/attribute"
	"golang.org/x/oauth2"

	"github.com/serhii12/keelson/app/sdk/auth"
	"github.com/serhii12/keelson/app/sdk/errs"
	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/business/domain/auditbus"
	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/foundation/otel"
	"github.com/serhii12/keelson/foundation/secret"
	"github.com/serhii12/keelson/foundation/web"
)

const bindingCookie = "__Host-keelson_login"

type api struct {
	log           *slog.Logger
	provider      *auth.Provider
	clientID      string
	clientSecret  secret.String
	redirectURL   string
	users         *userbus.Business
	sessions      *sessionbus.Business
	audit         *auditbus.Business
	sessionMaxAge time.Duration
	clientIP      mid.IPSource
}

func (a *api) client(ctx context.Context) (*oauth2.Config, *oidc.IDTokenVerifier, error) {
	prov, err := a.provider.Get(ctx)
	if err != nil {
		return nil, nil, err
	}
	oc := &oauth2.Config{
		ClientID:     a.clientID,
		ClientSecret: a.clientSecret.Reveal(),
		Endpoint:     prov.Endpoint(),
		RedirectURL:  a.redirectURL,
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}
	idVerifier := prov.Verifier(&oidc.Config{ClientID: a.clientID, SupportedSigningAlgs: []string{oidc.RS256}})
	return oc, idVerifier, nil
}

func (a *api) login(ctx context.Context, r *http.Request) web.Encoder {
	oc, _, err := a.client(ctx)
	if err != nil {
		return errs.Wrap(errs.Unavailable, err, "")
	}

	returnTo := safeReturnTo(r.URL.Query().Get("return_to"))

	state := sessionbus.NewToken()
	binding := sessionbus.NewToken()
	nonce := sessionbus.NewToken()
	verifier := oauth2.GenerateVerifier()

	err = a.sessions.SaveLogin(ctx, sessionbus.LoginState{
		StateHash:   sessionbus.Hash(state),
		BindingHash: sessionbus.Hash(binding),
		Verifier:    verifier,
		Nonce:       nonce,
		ReturnTo:    returnTo,
	})
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}

	// The binding cookie stops a forged callback link from signing a victim in
	// to an attacker's account. It is Lax because the callback is a cross-site redirect.
	cookie := &http.Cookie{
		Name: bindingCookie, Value: binding, Path: "/", MaxAge: 600,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	}

	url := oc.AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return web.Redirect{Location: url, Cookies: []*http.Cookie{cookie}}
}

func (a *api) callback(ctx context.Context, r *http.Request) web.Encoder {
	oc, idVerifier, err := a.client(ctx)
	if err != nil {
		return errs.Wrap(errs.Unavailable, err, "")
	}

	clearBinding := &http.Cookie{Name: bindingCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	fail := func(reason string, err error) web.Encoder {
		a.log.DebugContext(ctx, "sign-in failed", "reason", reason, "err", err)
		mid.AddEvent(ctx, attribute.String("app.auth.failure_reason", reason))
		a.record(ctx, r, auditbus.Event{Action: "auth.login", Outcome: "failure"})
		return web.Redirect{Location: "/signin?error=1", Cookies: []*http.Cookie{clearBinding}}
	}

	q := r.URL.Query()
	if iss := q.Get("iss"); iss != "" && iss != a.provider.Issuer() { // RFC 9207 mix-up defense
		return fail("issuer mismatch", nil)
	}
	if e := q.Get("error"); e != "" {
		return fail("provider error", errors.New(e))
	}

	binding, err := r.Cookie(bindingCookie)
	if err != nil {
		return fail("binding cookie missing", err)
	}
	ls, err := a.sessions.ConsumeLogin(ctx, sessionbus.Hash(q.Get("state")), sessionbus.Hash(binding.Value))
	if err != nil {
		return fail("state", err)
	}

	xctx := context.WithValue(ctx, oauth2.HTTPClient, a.provider.Client())
	tok, err := oc.Exchange(xctx, q.Get("code"), oauth2.VerifierOption(ls.Verifier))
	if err != nil {
		return fail("code exchange", err)
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok {
		return fail("no id_token", nil)
	}
	idt, err := idVerifier.Verify(ctx, rawID)
	if err != nil {
		return fail("id_token", err)
	}
	if idt.Nonce != ls.Nonce {
		return fail("nonce", nil)
	}

	var claims struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	err = idt.Claims(&claims)
	if err != nil {
		return fail("claims", err)
	}

	u, ms, err := a.users.SignIn(ctx, userbus.Identity{Issuer: idt.Issuer, Subject: idt.Subject, Email: claims.Email, Name: claims.Name})
	if err != nil || len(ms) == 0 {
		return fail("user", err)
	}

	token, s, err := a.sessions.Create(ctx, u.ID, ms[0].TenantID)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}

	a.record(ctx, r, auditbus.Event{TenantID: s.TenantID, UserID: u.ID, Action: "auth.login", Outcome: "success"})
	return web.Redirect{Location: ls.ReturnTo, Cookies: []*http.Cookie{clearBinding, a.sessionCookie(token)}}
}

func (a *api) logout(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)
	if c, err := r.Cookie(auth.SessionCookie); err == nil {
		if err := a.sessions.Revoke(ctx, c.Value); err != nil {
			return errs.Wrap(errs.Internal, err, "")
		}
	}
	a.record(ctx, r, auditbus.Event{TenantID: p.TenantID, UserID: p.UserID, Actor: p.Actor(), Action: "auth.logout", Outcome: "success"})

	expired := &http.Cookie{Name: auth.SessionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode}
	return web.NoContent{Cookies: []*http.Cookie{expired}}
}

// Me is the current user and tenant.
type Me struct {
	UserID      string       `json:"user_id"`
	Email       string       `json:"email"`
	Name        string       `json:"name"`
	TenantID    string       `json:"tenant_id"`
	Role        string       `json:"role"`
	Memberships []Membership `json:"memberships"`
}

// Membership is one tenant the user belongs to.
type Membership struct {
	TenantID   string `json:"tenant_id"`
	TenantName string `json:"tenant_name"`
	Role       string `json:"role"`
}

// Encode implements web.Encoder.
func (m Me) Encode() ([]byte, string, error) {
	data, err := json.Marshal(m)
	return data, web.JSONContentType, err
}

func (a *api) me(ctx context.Context, _ *http.Request) web.Encoder {
	p := mustPrincipal(ctx)

	u, err := a.users.QueryByID(ctx, p.UserID)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}
	ms, err := a.users.Memberships(ctx, p.UserID)
	if err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}

	out := Me{
		UserID: u.ID.String(), Email: u.Email, Name: u.Name,
		TenantID: p.TenantID.String(), Role: string(p.Role),
		Memberships: make([]Membership, 0, len(ms)),
	}
	for _, m := range ms {
		out.Memberships = append(out.Memberships, Membership{TenantID: m.TenantID.String(), TenantName: m.TenantName, Role: string(m.Role)})
	}
	return out
}

// SwitchTenant is the request to change the active tenant.
type SwitchTenant struct {
	TenantID string `json:"tenant_id"`
}

// Validate implements web.Validator.
func (s SwitchTenant) Validate() error {
	if _, err := uuid.Parse(s.TenantID); err != nil {
		return web.FieldErrors{{Field: "tenant_id", Message: "must be a UUID"}}
	}
	return nil
}

func (a *api) switchTenant(ctx context.Context, r *http.Request) web.Encoder {
	p := mustPrincipal(ctx)

	var req SwitchTenant
	if err := web.Decode(r, &req); err != nil {
		return errs.From(err)
	}
	tid, err := uuid.Parse(req.TenantID)
	if err != nil {
		return errs.InvalidFields(web.FieldErrors{{Field: "tenant_id", Message: "must be a UUID"}})
	}

	// Not a member and no such tenant look the same to the caller.
	if _, err := a.users.Membership(ctx, tid, p.UserID); err != nil {
		if errors.Is(err, userbus.ErrNotMember) {
			return errs.Errorf(errs.NotFound, "Tenant not found.")
		}
		return errs.Wrap(errs.Internal, err, "")
	}
	if err := a.sessions.SwitchTenant(ctx, p.SessionID, tid); err != nil {
		return errs.Wrap(errs.Internal, err, "")
	}

	a.record(ctx, r, auditbus.Event{TenantID: tid, UserID: p.UserID, Actor: p.Actor(), Action: "auth.switch_tenant", Outcome: "success"})
	p.TenantID = tid
	return a.me(auth.WithPrincipal(ctx, p), r)
}

func (a *api) sessionCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name: auth.SessionCookie, Value: token, Path: "/", MaxAge: int(a.sessionMaxAge.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

func (a *api) record(ctx context.Context, r *http.Request, e auditbus.Event) {
	e.IP = a.clientIP.ClientIP(r)
	e.UserAgent = r.UserAgent()
	e.TraceID = otel.TraceID(ctx)
	if err := a.audit.Record(ctx, e); err != nil {
		a.log.ErrorContext(ctx, "audit write failed", "action", e.Action, "err", err)
	}
}

// safeReturnTo allows only a local path. Browsers treat "//evil.test" and
// "/\evil.test" as other hosts, and drop tabs and newlines before they parse,
// so "/\t/evil.test" is "//evil.test" too. Any control byte or backslash
// fails.
func safeReturnTo(s string) string {
	if s == "" || len(s) > 512 || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") ||
		strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f || r == '\\' }) {
		return "/"
	}
	if u, err := url.Parse(s); err != nil || u.Scheme != "" || u.Host != "" || u.User != nil {
		return "/"
	}
	return s
}

func mustPrincipal(ctx context.Context) auth.Principal {
	p, _ := auth.GetPrincipal(ctx)
	return p
}
