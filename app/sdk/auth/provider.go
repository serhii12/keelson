package auth

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/serhii12/keelson/foundation/otel"
)

const (
	discoveryTimeout = 3 * time.Second
	retryInterval    = 5 * time.Second
)

// ErrProviderUnavailable means OIDC discovery has failed and the next retry
// is not due yet.
var ErrProviderUnavailable = errors.New("identity provider unavailable")

// Provider discovers the OIDC provider on first use and retries after a
// failure, so an unreachable issuer never stops the app from starting.
type Provider struct {
	log    *slog.Logger
	issuer string
	client *http.Client

	mu      sync.Mutex
	oidc    *oidc.Provider
	keys    *keySet
	err     error
	lastTry time.Time
}

// NewProvider returns a Provider for issuer. It makes no network call.
func NewProvider(log *slog.Logger, issuer string) *Provider {
	return &Provider{log: log, issuer: issuer, client: otel.HTTPClient(10 * time.Second)}
}

// Client returns the traced HTTP client for calls to the provider.
func (p *Provider) Client() *http.Client { return p.client }

// Issuer returns the configured issuer URL.
func (p *Provider) Issuer() string { return p.issuer }

// Get returns the discovered provider. After a failure it returns the same
// error without a network call until the retry interval has passed.
func (p *Provider) Get(ctx context.Context) (*oidc.Provider, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.oidc != nil {
		return p.oidc, nil
	}
	if !p.lastTry.IsZero() && time.Since(p.lastTry) < retryInterval {
		return nil, p.err
	}
	p.lastTry = time.Now()

	dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discoveryTimeout)
	defer cancel()
	// The key set keeps the client from this context for later JWKS fetches.
	prov, err := oidc.NewProvider(oidc.ClientContext(dctx, p.client), p.issuer)
	if err != nil {
		p.err = fmt.Errorf("%w: %w", ErrProviderUnavailable, err)
		p.log.WarnContext(ctx, "oidc discovery failed", "issuer", p.issuer, "err", err)
		return nil, p.err
	}
	var doc struct {
		JWKSURI string `json:"jwks_uri"`
	}
	if err := prov.Claims(&doc); err != nil || doc.JWKSURI == "" {
		p.err = fmt.Errorf("%w: discovery has no jwks_uri", ErrProviderUnavailable)
		return nil, p.err
	}
	p.oidc, p.keys = prov, newKeySet(doc.JWKSURI, p.client)
	return prov, nil
}

// Verifier returns a token verifier that shares one rate-limited key set.
func (p *Provider) Verifier(ctx context.Context, cfg *oidc.Config) (*oidc.IDTokenVerifier, error) {
	if _, err := p.Get(ctx); err != nil {
		return nil, err
	}
	return oidc.NewVerifier(p.issuer, p.keys, cfg), nil
}
