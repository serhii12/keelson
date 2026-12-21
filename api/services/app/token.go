package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type tokenResult struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
	Audience    string `json:"audience"`
	User        string `json:"user"`
}

func tokenFlags(fs *flag.FlagSet) func(env) error {
	user := fs.String("user", seedSubject, "the fake IdP user to sign in as")
	scope := fs.String("scope", "projects:read projects:write agents:run", "space-separated API scopes")
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		if cfg.Env != "dev" {
			return &cliError{Code: "permission_denied", Message: "token is refused unless APP_ENV is dev.", Hint: "Get a token from your identity provider.", exit: exitFailure}
		}
		res, err := devToken(e.ctx, cfg, *user, *scope)
		if err != nil {
			return err
		}
		return emit(e, res, func(w io.Writer) error {
			_, err := fmt.Fprintln(w, res.AccessToken)
			return err
		})
	}
}

// devToken signs in at the fake IdP with the same PKCE code flow that a
// browser uses, and asks for a token whose audience is this app's MCP
// endpoint. The fake IdP approves a user without a password.
func devToken(ctx context.Context, cfg Config, user, scope string) (tokenResult, error) {
	issuer := strings.TrimSuffix(cfg.OIDC.Issuer, "/")
	origin := strings.TrimSuffix(cfg.Web.PublicOrigin, "/")
	resource := origin + "/mcp"
	redirect := origin + "/auth/callback"
	unreachable := func(err error) error {
		return &cliError{
			Code: "unavailable", Message: "The fake IdP at OIDC_ISSUER " + issuer + " did not answer: " + err.Error(),
			Hint: "Start it with make fakeidp, then run bin/app token again.", exit: exitFailure,
		}
	}
	client := &http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	var disc struct {
		DevelopmentOnly bool `json:"development_only"`
	}
	if err := getJSON(ctx, client, issuer+"/.well-known/openid-configuration", &disc); err != nil {
		return tokenResult{}, unreachable(err)
	}
	if !disc.DevelopmentOnly {
		return tokenResult{}, &cliError{
			Code: "permission_denied", Message: "OIDC_ISSUER " + issuer + " is not the fake IdP.",
			Hint: "token works with make fakeidp only. Get a token from your identity provider.", exit: exitFailure,
		}
	}

	verifier := rand.Text() + rand.Text()
	sum := sha256.Sum256([]byte(verifier))
	form := url.Values{
		"response_type": {"code"}, "client_id": {cfg.OIDC.ClientID}, "redirect_uri": {redirect},
		"state": {rand.Text()}, "nonce": {rand.Text()}, "scope": {"openid " + scope}, "resource": {resource},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "sub": {user},
	}
	resp, err := postForm(ctx, client, issuer+"/authorize", form)
	if err != nil {
		return tokenResult{}, unreachable(err)
	}
	loc, err := url.Parse(resp.Header.Get("Location"))
	code := ""
	if err == nil {
		code = loc.Query().Get("code")
	}
	if resp.StatusCode != http.StatusSeeOther || code == "" {
		return tokenResult{}, &cliError{
			Code: "precondition_failed", Message: "The fake IdP refused the sign-in of " + user + ": " + strings.TrimSpace(string(resp.body)),
			Hint: "Use --user alice, bob or carol, and run make fakeidp with the same .env as the app, so it registers " + redirect + ".", exit: exitFailure,
		}
	}

	resp, err = postForm(ctx, client, issuer+"/token", url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "code_verifier": {verifier}, "redirect_uri": {redirect},
		"resource": {resource}, "client_id": {cfg.OIDC.ClientID}, "client_secret": {cfg.OIDC.ClientSecret.Reveal()},
	})
	if err != nil {
		return tokenResult{}, unreachable(err)
	}
	var tok struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal(resp.body, &tok) != nil || tok.AccessToken == "" {
		return tokenResult{}, &cliError{
			Code: "precondition_failed", Message: "The fake IdP refused the token request: " + strings.TrimSpace(string(resp.body)),
			Hint: "Check that OIDC_CLIENT_ID and OIDC_CLIENT_SECRET match the fake IdP.", exit: exitFailure,
		}
	}
	return tokenResult{AccessToken: tok.AccessToken, ExpiresIn: tok.ExpiresIn, Audience: resource, User: user}, nil
}

type formResponse struct {
	StatusCode int
	Header     http.Header
	body       []byte
}

func postForm(ctx context.Context, c *http.Client, target string, form url.Values) (formResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, strings.NewReader(form.Encode()))
	if err != nil {
		return formResponse{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.Do(req)
	if err != nil {
		return formResponse{}, err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	cerr := resp.Body.Close()
	return formResponse{StatusCode: resp.StatusCode, Header: resp.Header, body: body}, errors.Join(rerr, cerr)
}

func getJSON[T any](ctx context.Context, c *http.Client, target string, v *T) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, http.NoBody)
	if err != nil {
		return err
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	body, rerr := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if cerr := resp.Body.Close(); rerr == nil {
		rerr = cerr
	}
	if rerr != nil {
		return rerr
	}
	if resp.StatusCode != http.StatusOK {
		return errors.New(resp.Status)
	}
	return json.Unmarshal(body, v)
}
