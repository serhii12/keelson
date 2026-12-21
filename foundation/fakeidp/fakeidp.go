// Package fakeidp is an OpenID Connect provider for local development and
// tests. Never deploy it.
package fakeidp

import (
	"bytes"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// User is a person who can sign in.
type User struct {
	Subject string
	Email   string
	Name    string
}

// Config describes the one registered client.
type Config struct {
	Issuer       string
	ClientID     string
	ClientSecret string
	RedirectURIs []string
	APIAudience  string
	Users        []User
}

// IdP is the provider and an http.Handler.
type IdP struct {
	cfg  Config
	key  *rsa.PrivateKey
	kid  string
	mux  *http.ServeMux
	mu   sync.Mutex
	code map[string]grant
}

type grant struct {
	sub       string
	nonce     string
	challenge string
	redirect  string
	scope     string
	resource  string
	expires   time.Time
}

// New returns a provider with a fresh RSA key.
func New(cfg Config) (*IdP, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}

	p := &IdP{cfg: cfg, key: key, kid: rand.Text()[:12], mux: http.NewServeMux(), code: map[string]grant{}}
	p.mux.HandleFunc("GET /.well-known/openid-configuration", p.discovery)
	p.mux.HandleFunc("GET /jwks", p.jwks)
	p.mux.HandleFunc("GET /authorize", p.authorize)
	p.mux.HandleFunc("POST /authorize", p.approve)
	p.mux.HandleFunc("POST /token", p.token)

	return p, nil
}

// SetIssuer sets the issuer after the listener address is known.
func (p *IdP) SetIssuer(issuer string) { p.cfg.Issuer = strings.TrimRight(issuer, "/") }

// ServeHTTP implements http.Handler.
func (p *IdP) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.mux.ServeHTTP(w, r) }

// PrivateKey returns the signing key, for tests that forge tokens.
func (p *IdP) PrivateKey() *rsa.PrivateKey { return p.key }

// KeyID returns the kid of the signing key.
func (p *IdP) KeyID() string { return p.kid }

// AccessToken mints an RFC 9068 access token for sub with the API audience.
func (p *IdP) AccessToken(sub string, scopes []string, ttl time.Duration) (string, error) {
	return p.AccessTokenFor(sub, p.cfg.APIAudience, scopes, ttl)
}

// AccessTokenFor mints an access token whose audience is resource, as an
// RFC 8707 resource indicator asks.
func (p *IdP) AccessTokenFor(sub, resource string, scopes []string, ttl time.Duration) (string, error) {
	now := time.Now()
	return Sign(RS256(p.key), p.kid, "at+jwt", Claims{
		Issuer:   p.cfg.Issuer,
		Subject:  sub,
		Audience: resource,
		ClientID: p.cfg.ClientID,
		Scope:    strings.Join(scopes, " "),
		IssuedAt: now.Unix(),
		Expiry:   now.Add(ttl).Unix(),
		JWTID:    rand.Text(),
	})
}

// Claims is the payload of a signed token. Zero fields are left out.
type Claims struct {
	Issuer    string `json:"iss,omitzero"`
	Subject   string `json:"sub,omitzero"`
	Audience  string `json:"aud,omitzero"`
	ClientID  string `json:"client_id,omitzero"`
	AZP       string `json:"azp,omitzero"`
	Act       *Actor `json:"act,omitzero"`
	Scope     string `json:"scope,omitzero"`
	OrgID     string `json:"org_id,omitzero"`
	Nonce     string `json:"nonce,omitzero"`
	Email     string `json:"email,omitzero"`
	Name      string `json:"name,omitzero"`
	IssuedAt  int64  `json:"iat,omitzero"`
	NotBefore int64  `json:"nbf,omitzero"`
	Expiry    int64  `json:"exp,omitzero"`
	JWTID     string `json:"jti,omitzero"`
}

// Actor is an RFC 8693 act claim. Act holds the earlier actor in a chain.
type Actor struct {
	Sub string `json:"sub"`
	Act *Actor `json:"act,omitzero"`
}

// Key signs a token and names its alg header. Build one with RS256, RS384, HS256 or None.
type Key struct {
	alg     string
	private *rsa.PrivateKey
	secret  []byte
}

// RS256 returns a key that signs with RSASSA-PKCS1-v1_5 and SHA-256.
func RS256(k *rsa.PrivateKey) Key { return Key{alg: "RS256", private: k} }

// RS384 returns a key that signs with RSASSA-PKCS1-v1_5 and SHA-384, a valid
// RSA signature with an algorithm the verifier must not accept.
func RS384(k *rsa.PrivateKey) Key { return Key{alg: "RS384", private: k} }

// HS256 returns a key that signs with HMAC SHA-256, so tests can forge
// tokens with a public key as the secret.
func HS256(secret []byte) Key { return Key{alg: "HS256", secret: secret} }

// None returns a key that leaves the signature empty.
func None() Key { return Key{alg: "none"} }

func (k Key) sign(input string) ([]byte, error) {
	switch k.alg {
	case "RS256":
		digest := sha256.Sum256([]byte(input))
		return rsa.SignPKCS1v15(nil, k.private, crypto.SHA256, digest[:])
	case "RS384":
		digest := sha512.Sum384([]byte(input))
		return rsa.SignPKCS1v15(nil, k.private, crypto.SHA384, digest[:])
	case "HS256":
		m := hmac.New(sha256.New, k.secret)
		m.Write([]byte(input))
		return m.Sum(nil), nil
	}
	return nil, nil
}

type header struct {
	Alg string `json:"alg"`
	Typ string `json:"typ"`
	Kid string `json:"kid,omitzero"`
}

// Sign builds a compact JWS, so tests can forge tokens the verifier must refuse.
func Sign(key Key, kid, typ string, claims Claims) (string, error) {
	h, err := json.Marshal(header{Alg: key.alg, Typ: typ, Kid: kid})
	if err != nil {
		return "", err
	}
	c, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	input := b64(h) + "." + b64(c)
	sig, err := key.sign(input)
	if err != nil {
		return "", err
	}

	return input + "." + b64(sig), nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

type discoveryDoc struct {
	Issuer                            string   `json:"issuer"`
	AuthorizationEndpoint             string   `json:"authorization_endpoint"`
	TokenEndpoint                     string   `json:"token_endpoint"`
	JWKSURI                           string   `json:"jwks_uri"`
	ResponseTypesSupported            []string `json:"response_types_supported"`
	SubjectTypesSupported             []string `json:"subject_types_supported"`
	IDTokenSigningAlgValuesSupported  []string `json:"id_token_signing_alg_values_supported"`
	CodeChallengeMethodsSupported     []string `json:"code_challenge_methods_supported"`
	ScopesSupported                   []string `json:"scopes_supported"`
	TokenEndpointAuthMethodsSupported []string `json:"token_endpoint_auth_methods_supported"`
	// DevelopmentOnly marks this provider, so dev tools can refuse a real one.
	DevelopmentOnly bool `json:"development_only"`
}

func (p *IdP) discovery(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, discoveryDoc{
		Issuer:                            p.cfg.Issuer,
		AuthorizationEndpoint:             p.cfg.Issuer + "/authorize",
		TokenEndpoint:                     p.cfg.Issuer + "/token",
		JWKSURI:                           p.cfg.Issuer + "/jwks",
		ResponseTypesSupported:            []string{"code"},
		SubjectTypesSupported:             []string{"public"},
		IDTokenSigningAlgValuesSupported:  []string{"RS256"},
		CodeChallengeMethodsSupported:     []string{"S256"},
		ScopesSupported:                   []string{"openid", "email", "profile"},
		TokenEndpointAuthMethodsSupported: []string{"client_secret_basic", "client_secret_post"},
		DevelopmentOnly:                   true,
	})
}

type jwk struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwkSet struct {
	Keys []jwk `json:"keys"`
}

func (p *IdP) jwks(w http.ResponseWriter, _ *http.Request) {
	pub := p.key.PublicKey
	writeJSON(w, http.StatusOK, jwkSet{Keys: []jwk{{
		Kty: "RSA",
		Use: "sig",
		Alg: "RS256",
		Kid: p.kid,
		N:   b64(pub.N.Bytes()),
		E:   b64(big.NewInt(int64(pub.E)).Bytes()),
	}}})
}

var page = template.Must(template.New("authorize").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>Fake IdP</title></head>
<body><h1>Fake identity provider</h1><p>Development only. Pick a user.</p>
{{range .Users}}<form method="post" action="/authorize">
{{range $k, $v := $.Params}}<input type="hidden" name="{{$k}}" value="{{$v}}">{{end}}
<input type="hidden" name="sub" value="{{.Subject}}">
<button type="submit">Sign in as {{.Name}}</button></form>{{end}}
</body></html>`))

type authorizePage struct {
	Users  []User
	Params map[string]string
}

func (p *IdP) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if err := p.checkAuthorize(q); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	params := map[string]string{}
	for _, k := range []string{"client_id", "redirect_uri", "state", "nonce", "code_challenge", "code_challenge_method", "scope", "response_type", "resource"} {
		params[k] = q.Get(k)
	}

	var buf bytes.Buffer
	if err := page.Execute(&buf, authorizePage{Users: p.cfg.Users, Params: params}); err != nil {
		http.Error(w, "template failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

func (p *IdP) checkAuthorize(q url.Values) error {
	switch {
	case q.Get("response_type") != "code":
		return errors.New("response_type must be code")
	case q.Get("client_id") != p.cfg.ClientID:
		return errors.New("unknown client")
	case !slices.Contains(p.cfg.RedirectURIs, q.Get("redirect_uri")):
		return errors.New("redirect_uri is not registered")
	case q.Get("code_challenge_method") != "S256" || q.Get("code_challenge") == "":
		return errors.New("PKCE S256 is required")
	case q.Get("state") == "" || q.Get("nonce") == "":
		return errors.New("state and nonce are required")
	}
	return nil
}

func (p *IdP) approve(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	q := r.PostForm
	if err := p.checkAuthorize(q); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if _, ok := p.user(q.Get("sub")); !ok {
		http.Error(w, "unknown user", http.StatusBadRequest)
		return
	}

	code := rand.Text()
	p.mu.Lock()
	p.code[code] = grant{
		sub:       q.Get("sub"),
		nonce:     q.Get("nonce"),
		challenge: q.Get("code_challenge"),
		redirect:  q.Get("redirect_uri"),
		scope:     q.Get("scope"),
		resource:  q.Get("resource"),
		expires:   time.Now().Add(time.Minute),
	}
	p.mu.Unlock()

	target, err := url.Parse(q.Get("redirect_uri"))
	if err != nil {
		http.Error(w, "bad redirect_uri", http.StatusBadRequest)
		return
	}
	v := target.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	v.Set("iss", p.cfg.Issuer) // RFC 9207 mix-up defense
	target.RawQuery = v.Encode()
	http.Redirect(w, r, target.String(), http.StatusSeeOther) //nolint:gosec // checkAuthorize allowed only a registered redirect_uri
}

func (p *IdP) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		tokenError(w, "invalid_request")
		return
	}

	id, secret, ok := r.BasicAuth()
	if !ok {
		id, secret = r.PostForm.Get("client_id"), r.PostForm.Get("client_secret")
	}
	if id != p.cfg.ClientID || !hmac.Equal([]byte(secret), []byte(p.cfg.ClientSecret)) {
		tokenError(w, "invalid_client")
		return
	}
	if r.PostForm.Get("grant_type") != "authorization_code" {
		tokenError(w, "unsupported_grant_type")
		return
	}

	code := r.PostForm.Get("code")
	p.mu.Lock()
	g, found := p.code[code]
	delete(p.code, code)
	p.mu.Unlock()

	sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
	switch {
	case !found, time.Now().After(g.expires), g.redirect != r.PostForm.Get("redirect_uri"):
		tokenError(w, "invalid_grant")
		return
	case b64(sum[:]) != g.challenge:
		tokenError(w, "invalid_grant")
		return
	case r.PostForm.Get("resource") != "" && r.PostForm.Get("resource") != g.resource:
		tokenError(w, "invalid_target")
		return
	}

	u, _ := p.user(g.sub)
	now := time.Now()
	idToken, err := Sign(RS256(p.key), p.kid, "JWT", Claims{
		Issuer:   p.cfg.Issuer,
		Subject:  u.Subject,
		Audience: p.cfg.ClientID,
		Nonce:    g.nonce,
		Email:    u.Email,
		Name:     u.Name,
		IssuedAt: now.Unix(),
		Expiry:   now.Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		tokenError(w, "server_error")
		return
	}
	audience, scopes := p.cfg.APIAudience, []string{"projects:read", "projects:write", "agents:run"}
	if g.resource != "" {
		audience = g.resource
	}
	if requested := apiScopes(g.scope); len(requested) > 0 {
		scopes = requested
	}
	accessToken, err := p.AccessTokenFor(u.Subject, audience, scopes, 10*time.Minute)
	if err != nil {
		tokenError(w, "server_error")
		return
	}

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, tokenResponse{
		AccessToken: accessToken,
		IDToken:     idToken,
		TokenType:   "Bearer",
		ExpiresIn:   600,
	})
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
}

// apiScopes keeps the requested scopes that name an API permission, such
// as projects:read, and drops the OpenID ones.
func apiScopes(scope string) []string {
	var out []string
	for s := range strings.FieldsSeq(scope) {
		if strings.Contains(s, ":") {
			out = append(out, s)
		}
	}
	return out
}

func (p *IdP) user(sub string) (User, bool) {
	for _, u := range p.cfg.Users {
		if u.Subject == sub {
			return u, true
		}
	}
	return User{}, false
}

type tokenErrorBody struct {
	Error string `json:"error"`
}

func tokenError(w http.ResponseWriter, code string) {
	writeJSON(w, http.StatusBadRequest, tokenErrorBody{Error: code})
}

func writeJSON[T any](w http.ResponseWriter, status int, v T) {
	data, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "encode failed", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
