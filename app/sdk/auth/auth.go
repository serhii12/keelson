// Package auth turns a session cookie or a bearer access token into a
// verified Principal. Every failure returns the same error, so a response
// tells an attacker nothing.
package auth

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/serhii12/keelson/business/domain/sessionbus"
	"github.com/serhii12/keelson/business/domain/userbus"
	"github.com/serhii12/keelson/business/types/actor"
	"github.com/serhii12/keelson/business/types/scope"
)

// Kind is the credential that authenticated the principal.
type Kind string

// Credential kinds.
const (
	KindSession Kind = "session"
	KindBearer  Kind = "bearer"
)

// Access is the set of credentials a route accepts. The zero value accepts
// none, so a route that forgets to set it denies every caller and gets an
// empty inventory label, which the route test refuses.
type Access uint8

// Access flags. Public must be named. It cannot be combined with the others.
const (
	Public Access = 1 << iota
	Session
	Bearer
)

// Label returns the inventory label of a, or "" when a accepts nothing.
func (a Access) Label() string {
	if a == Public {
		return "public"
	}
	var parts []string
	if a&Session != 0 {
		parts = append(parts, "session")
	}
	if a&Bearer != 0 {
		parts = append(parts, "bearer")
	}
	return strings.Join(parts, "|")
}

// Scopes a principal can hold.
const (
	ScopeProjectsRead  = scope.ProjectsRead
	ScopeProjectsWrite = scope.ProjectsWrite
	ScopeAgentsRun     = scope.AgentsRun
	ScopeWebhooks      = scope.Webhooks
	ScopeActivityRead  = scope.ActivityRead
)

var sessionScopes = []string{ScopeProjectsRead, ScopeProjectsWrite, ScopeAgentsRun, ScopeWebhooks, ScopeActivityRead}

// Cookie and header names.
const (
	SessionCookie = "__Host-keelson_session"
	CSRFHeader    = "X-CSRF-Protection"
)

// ErrUnauthenticated is the one error every authentication failure returns.
var ErrUnauthenticated = errors.New("authentication required")

// Principal is the verified caller. UserID is the person whose rights the
// call uses. When an agent acts for that person, ActorKind is agent.
type Principal struct {
	Kind      Kind
	UserID    uuid.UUID
	TenantID  uuid.UUID
	Role      userbus.Role
	SessionID uuid.UUID
	Scopes    []string
	ClientID  string
	ActorKind actor.Kind
	// ActorID is the outermost act.sub of a delegated token.
	ActorID    string
	OnBehalfOf uuid.UUID
}

// Actor returns who acts for the audit trail. Only the agent runner knows
// an agent run id, so a principal from a request never carries one.
func (p Principal) Actor() actor.Actor {
	return actor.Actor{Kind: p.ActorKind, ClientID: p.ClientID}
}

// AsAgent marks p as an agent that acts for its user. The MCP door uses it,
// because every MCP client is software acting for a person.
func (p Principal) AsAgent() Principal {
	p.ActorKind, p.OnBehalfOf = actor.Agent, p.UserID
	if p.ActorID == "" {
		p.ActorID = p.ClientID
	}
	return p
}

// IsPerson reports whether a person sent the request from the browser
// session. Software that holds a user's bearer token is not that person.
func (p Principal) IsPerson() bool { return p.Kind == KindSession && p.ActorKind == actor.Human }

// HasScope reports whether p was granted scope.
func (p Principal) HasScope(s string) bool { return slices.Contains(p.Scopes, s) }

type ctxKey struct{}

// WithPrincipal stores p in ctx.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// GetPrincipal returns the principal, or false on a public route.
func GetPrincipal(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}

// Config configures the Authenticator. MaxTokenLifetime caps exp - iat of
// a bearer token. Zero means DefaultMaxTokenLifetime.
type Config struct {
	Provider         *Provider
	APIAudience      string
	MaxTokenLifetime time.Duration
}

// DefaultMaxTokenLifetime is the longest bearer token lifetime accepted when
// Config sets none. A stolen token is good for at most this long.
const DefaultMaxTokenLifetime = 15 * time.Minute

// Authenticator verifies credentials.
type Authenticator struct {
	log         *slog.Logger
	users       *userbus.Business
	sessions    *sessionbus.Business
	provider    *Provider
	audience    string
	maxLifetime time.Duration
}

// New returns an Authenticator. It makes no network call.
func New(log *slog.Logger, users *userbus.Business, sessions *sessionbus.Business, cfg Config) *Authenticator {
	return &Authenticator{
		log: log, users: users, sessions: sessions, provider: cfg.Provider, audience: cfg.APIAudience,
		maxLifetime: cmp.Or(cfg.MaxTokenLifetime, DefaultMaxTokenLifetime),
	}
}

// ForAudience returns an Authenticator that accepts only bearer tokens
// issued for audience, such as the MCP resource URL.
func (a *Authenticator) ForAudience(audience string) *Authenticator {
	c := *a
	c.audience = audience
	return &c
}

// Scopes returns every scope a credential can hold.
func Scopes() []string { return slices.Clone(sessionScopes) }

// Authenticate verifies the credential that access allows.
func (a *Authenticator) Authenticate(ctx context.Context, r *http.Request, access Access) (Principal, error) {
	if raw, ok := bearerToken(r); ok && access&Bearer != 0 {
		return a.fail(ctx, "bearer")(a.bearer(ctx, raw))
	}
	if c, err := r.Cookie(SessionCookie); err == nil && access&Session != 0 {
		return a.fail(ctx, "session")(a.session(ctx, r, c.Value))
	}
	a.log.DebugContext(ctx, "auth failed", "kind", "none", "reason", "no accepted credential")
	return Principal{}, ErrUnauthenticated
}

func (a *Authenticator) fail(ctx context.Context, kind string) func(Principal, error) (Principal, error) {
	return func(p Principal, err error) (Principal, error) {
		if err == nil {
			return p, nil
		}
		a.log.DebugContext(ctx, "auth failed", "kind", kind, "reason", err.Error())
		return Principal{}, ErrUnauthenticated
	}
}

func bearerToken(r *http.Request) (string, bool) {
	scheme, tok, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || tok == "" {
		return "", false
	}
	return strings.TrimSpace(tok), true
}

type accessClaims struct {
	Scope    string         `json:"scope"`
	ClientID string         `json:"client_id"`
	AZP      string         `json:"azp"`
	OrgID    string         `json:"org_id"`
	Act      jsontext.Value `json:"act"`
	// NotBefore is read here because the verifier allows a 5 minute skew.
	NotBefore float64 `json:"nbf"`
}

// actClaim is the RFC 8693 act claim. The outermost actor is the current
// one; nested act members are earlier actors and only informational, so
// they are not read.
type actClaim struct {
	Sub string `json:"sub"`
}

func (a *Authenticator) bearer(ctx context.Context, raw string) (Principal, error) {
	if err := checkHeader(raw); err != nil {
		return Principal{}, err
	}

	verifier, err := a.provider.Verifier(ctx, &oidc.Config{
		ClientID:             a.audience,           // aud must contain the API, so ID tokens for the SPA client fail
		SupportedSigningAlgs: []string{oidc.RS256}, // pinned: the token header never picks the algorithm
	})
	if err != nil {
		return Principal{}, err
	}
	tok, err := verifier.Verify(ctx, raw)
	if err != nil {
		return Principal{}, err
	}
	// RFC 9068 requires iat. Without it the lifetime cannot be checked, and
	// an iat in the future would stretch the cap past exp - iat.
	now := time.Now()
	if tok.IssuedAt.IsZero() || tok.Expiry.Sub(tok.IssuedAt) > a.maxLifetime || tok.IssuedAt.After(now.Add(clockSkew)) {
		return Principal{}, errors.New("token lifetime is missing, over the cap or starts in the future")
	}

	var c accessClaims
	err = tok.Claims(&c)
	if err != nil {
		return Principal{}, err
	}
	if c.NotBefore > float64(now.Add(clockSkew).Unix()) {
		return Principal{}, errors.New("token is not valid yet")
	}
	agent, err := c.actor()
	if err != nil {
		return Principal{}, err
	}

	u, err := a.users.QueryByIdentity(ctx, tok.Issuer, tok.Subject)
	if err != nil {
		return Principal{}, err
	}
	if u.Disabled {
		return Principal{}, userbus.ErrDisabled
	}

	m, err := a.tenantFor(ctx, u.ID, c.OrgID)
	if err != nil {
		return Principal{}, err
	}

	p := Principal{
		Kind:      KindBearer,
		UserID:    u.ID,
		TenantID:  m.TenantID,
		Role:      m.Role,
		Scopes:    strings.Fields(c.Scope),
		ClientID:  cmp.Or(c.ClientID, c.AZP),
		ActorKind: actor.Human,
	}
	if agent != "" {
		p.ActorKind, p.ActorID, p.OnBehalfOf = actor.Agent, agent, u.ID
	}
	return p, nil
}

// clockSkew is how far ahead of this server's clock iat and nbf may be.
const clockSkew = time.Minute

// actor returns the outermost act.sub, or "" when the token has no act.
// An act member without a sub names no actor, so the token is refused
// rather than read as a person.
func (c accessClaims) actor() (string, error) {
	if len(c.Act) == 0 {
		return "", nil
	}
	var act actClaim
	if err := json.Unmarshal(c.Act, &act); err != nil || act.Sub == "" {
		return "", errors.New("act claim has no sub")
	}
	return act.Sub, nil
}

// tenantFor trusts the org_id claim only when a membership agrees. Without
// the claim, only a user with exactly one membership has a tenant.
func (a *Authenticator) tenantFor(ctx context.Context, userID uuid.UUID, orgID string) (userbus.Membership, error) {
	if orgID != "" {
		tid, err := uuid.Parse(orgID)
		if err != nil {
			return userbus.Membership{}, err
		}
		return a.users.Membership(ctx, tid, userID)
	}

	ms, err := a.users.Memberships(ctx, userID)
	if err != nil {
		return userbus.Membership{}, err
	}
	if len(ms) != 1 {
		return userbus.Membership{}, errors.New("token has no org_id and the user has several tenants")
	}
	return ms[0], nil
}

// checkHeader runs before any key lookup, so alg=none, HS256 signed with the
// public key, and ID tokens sent as access tokens never reach the verifier.
func checkHeader(raw string) error {
	head, _, ok := strings.Cut(raw, ".")
	if !ok {
		return errors.New("malformed token")
	}
	data, err := base64.RawURLEncoding.DecodeString(head)
	if err != nil {
		return errors.New("malformed header")
	}
	var h struct {
		Alg string `json:"alg"`
		Typ string `json:"typ"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(data, &h); err != nil {
		return errors.New("malformed header")
	}
	typ := strings.ToLower(h.Typ)
	switch {
	case h.Alg != oidc.RS256:
		return errors.New("alg not allowed")
	case typ != "at+jwt" && typ != "application/at+jwt":
		return errors.New("typ is not at+jwt")
	case h.Kid == "":
		return errors.New("kid missing")
	}
	return nil
}

func (a *Authenticator) session(ctx context.Context, r *http.Request, token string) (Principal, error) {
	s, err := a.sessions.Lookup(ctx, token)
	if err != nil {
		return Principal{}, err
	}

	// A cross-site form cannot set a custom header without a CORS preflight.
	if !isSafe(r.Method) && r.Header.Get(CSRFHeader) != "1" {
		return Principal{}, errors.New("missing CSRF header on unsafe method")
	}

	m, err := a.users.Membership(ctx, s.TenantID, s.UserID)
	if err != nil {
		return Principal{}, err
	}

	return Principal{
		Kind:      KindSession,
		UserID:    s.UserID,
		TenantID:  s.TenantID,
		Role:      m.Role,
		SessionID: s.ID,
		Scopes:    sessionScopes,
		ActorKind: actor.Human,
	}, nil
}

func isSafe(method string) bool {
	return method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions
}
