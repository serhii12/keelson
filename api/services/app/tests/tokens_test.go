package tests

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"net/http"
	"testing"
	"time"

	"github.com/serhii12/keelson/app/sdk/apitest"
	"github.com/serhii12/keelson/foundation/fakeidp"
)

func Test_BearerTokenVerification(t *testing.T) {
	t.Parallel()
	env := apitest.New(t)
	env.SignUp("alice")

	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&env.IdP.PrivateKey().PublicKey)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	claims := func(mod func(*fakeidp.Claims)) fakeidp.Claims {
		c := fakeidp.Claims{
			Issuer: env.IdPURL, Subject: "alice", Audience: apitest.APIAudience,
			Scope: "projects:read", IssuedAt: now.Unix(), Expiry: now.Add(5 * time.Minute).Unix(),
		}
		if mod != nil {
			mod(&c)
		}
		return c
	}
	sign := func(key fakeidp.Key, kid, typ string, c fakeidp.Claims) string {
		tok, err := fakeidp.Sign(key, kid, typ, c)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	kid := env.IdP.KeyID()
	key := fakeidp.RS256(env.IdP.PrivateKey())

	good := sign(key, kid, "at+jwt", claims(nil))
	if w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Bearer: good}); w.Code != http.StatusOK {
		t.Fatalf("valid token: want 200, got %d %s", w.Code, w.Body)
	}

	bad := map[string]string{
		"hs256-with-pubkey":   sign(fakeidp.HS256(pubDER), kid, "at+jwt", claims(nil)),
		"wrong-rsa-key":       sign(fakeidp.RS256(other), kid, "at+jwt", claims(nil)),
		"unknown-kid":         sign(key, "not-a-kid", "at+jwt", claims(nil)),
		"no-kid":              sign(key, "", "at+jwt", claims(nil)),
		"id-token-typ":        sign(key, kid, "JWT", claims(nil)),
		"expired":             sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Expiry = now.Add(-time.Minute).Unix() })),
		"wrong-audience":      sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Audience = apitest.ClientID })),
		"wrong-issuer":        sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Issuer = "https://evil.test" })),
		"unknown-subject":     sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Subject = "mallory" })),
		"tenant-not-a-member": sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.OrgID = "01945a3c-0000-7000-8000-000000000000" })),
		"garbage":             "not.a.token",
		"alg-none":            sign(fakeidp.None(), kid, "at+jwt", claims(nil)),
		"rs384":               sign(fakeidp.RS384(env.IdP.PrivateKey()), kid, "at+jwt", claims(nil)),
		"nbf-in-future": sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) {
			c.NotBefore, c.Expiry = now.Add(10*time.Minute).Unix(), now.Add(14*time.Minute).Unix()
		})),
		"no-exp":            sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Expiry = 0 })),
		"no-iat":            sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.IssuedAt = 0 })),
		"lifetime-over-cap": sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Expiry = now.Add(2 * time.Hour).Unix() })),
		"iat-a-year-ahead": sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) {
			c.IssuedAt, c.Expiry = now.AddDate(1, 0, 0).Unix(), now.AddDate(1, 0, 0).Add(10*time.Minute).Unix()
		})),
		"nbf-inside-verifier-skew": sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.NotBefore = now.Add(4 * time.Minute).Unix() })),
		"act-without-sub":          sign(key, kid, "at+jwt", claims(func(c *fakeidp.Claims) { c.Act = &fakeidp.Actor{Act: &fakeidp.Actor{Sub: "agent-1"}} })),
	}

	var firstBody string
	for name, tok := range bad {
		w := env.Do(apitest.Request{Method: http.MethodGet, Path: "/api/v1/projects", Bearer: tok})
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s: want 401, got %d", name, w.Code)
			continue
		}
		body := stripTrace(w.Body.String())
		if firstBody == "" {
			firstBody = body
		} else if body != firstBody {
			t.Errorf("%s: 401 body differs, which tells an attacker why it failed:\n%s\n%s", name, body, firstBody)
		}
	}
}
