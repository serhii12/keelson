package auth

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"

	"github.com/serhii12/keelson/foundation/fakeidp"
)

func TestForgedTokensDoNotRefetchTheKeySet(t *testing.T) {
	t.Parallel()
	var fetches atomic.Int32
	var rotated atomic.Bool
	idp, next := newIdP(t), newIdP(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			fetches.Add(1)
			if rotated.Load() {
				next.ServeHTTP(w, r)
				return
			}
		}
		idp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	idp.SetIssuer(srv.URL)
	next.SetIssuer(srv.URL)

	p := NewProvider(slog.New(slog.DiscardHandler), srv.URL)
	verify := func(signer *fakeidp.IdP) error {
		t.Helper()
		now := time.Now()
		tok, err := fakeidp.Sign(fakeidp.RS256(signer.PrivateKey()), signer.KeyID(), "at+jwt", fakeidp.Claims{
			Issuer: srv.URL, Subject: "alice", Audience: "api", IssuedAt: now.Unix(), Expiry: now.Add(time.Minute).Unix(),
		})
		if err != nil {
			t.Fatal(err)
		}
		v, err := p.Verifier(t.Context(), &oidc.Config{ClientID: "api", SupportedSigningAlgs: []string{oidc.RS256}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = v.Verify(t.Context(), tok)
		return err
	}

	if err := verify(idp); err != nil {
		t.Fatalf("a valid token: %v", err)
	}
	other := newIdP(t)
	for range 30 {
		if verify(other) == nil {
			t.Fatal("a token signed with an unknown key was accepted")
		}
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("30 forged tokens made %d JWKS fetches, want the first fetch only", n)
	}

	// After the interval, one failure refreshes the keys, so a rotation works.
	rotated.Store(true)
	p.keys.mu.Lock()
	p.keys.fetched = time.Now().Add(-jwksRefreshEvery)
	p.keys.mu.Unlock()
	if err := verify(next); err != nil {
		t.Fatalf("a token from the rotated key after the interval: %v", err)
	}
	if n := fetches.Load(); n != 2 {
		t.Fatalf("the rotation made %d fetches in all, want 2", n)
	}
}

func newIdP(t *testing.T) *fakeidp.IdP {
	t.Helper()
	idp, err := fakeidp.New(fakeidp.Config{ClientID: "spa"})
	if err != nil {
		t.Fatal(err)
	}
	return idp
}
