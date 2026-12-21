package main

import (
	"encoding/hex"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serhii12/keelson/app/sdk/mid"
	"github.com/serhii12/keelson/app/sdk/mux"
	"github.com/serhii12/keelson/business/sdk/sqldb"
	"github.com/serhii12/keelson/foundation/secret"
)

// Config is every setting, read from the environment. Run the binary with
// --help to list the variables.
type Config struct {
	Env    string `env:"APP_ENV" default:"dev" help:"dev, e2e or production"`
	GitSHA string `env:"GIT_SHA" default:"dev" help:"commit SHA served at /version.json; set by the image build"`

	Web struct {
		Host              string        `env:"HTTP_HOST" default:"0.0.0.0"`
		Port              int           `env:"PORT" default:"3000"`
		DebugAddr         string        `env:"DEBUG_ADDR" default:"127.0.0.1:6060" help:"pprof and expvar; must stay on loopback or a private network"`
		PublicOrigin      string        `env:"PUBLIC_ORIGIN" help:"scheme://host[:port] the browser uses; outside production the default is http://localhost:PORT"`
		CORSOrigins       []string      `env:"CORS_ORIGINS" help:"exact origins allowed to call the API cross-origin; empty for a same-origin app"`
		ClientIPHeader    string        `env:"CLIENT_IP_HEADER" help:"trusted client IP header, CF-Connecting-IP behind Cloudflare"`
		TrustedProxies    string        `env:"TRUSTED_PROXIES" default:"cloudflare" help:"comma-separated CIDRs of the edge proxy; CLIENT_IP_HEADER counts only from them. cloudflare means Cloudflare's published ranges"`
		MaxBodyBytes      int64         `env:"MAX_BODY_BYTES" default:"1048576"`
		ReadHeaderTimeout time.Duration `env:"READ_HEADER_TIMEOUT" default:"5s"`
		ReadTimeout       time.Duration `env:"READ_TIMEOUT" default:"15s"`
		WriteTimeout      time.Duration `env:"WRITE_TIMEOUT" default:"30s"`
		IdleTimeout       time.Duration `env:"IDLE_TIMEOUT" default:"120s"`
		RequestTimeout    time.Duration `env:"REQUEST_TIMEOUT" default:"30s" help:"deadline for one handler; an event stream ends on its own 5 minute limit"`
	}

	DB struct {
		URL        secret.String `env:"DATABASE_URL" help:"runtime role: DML only, owns no table; outside production the default is keelson_app on 127.0.0.1:5432/keelson"`
		MigrateURL secret.String `env:"MIGRATE_DATABASE_URL" help:"schema owner role for app migrate. Outside production the server also migrates with it at startup. Must be empty for the server in production"`
		MaxConns   int32         `env:"DB_MAX_CONNS" default:"10"`
	}

	OIDC struct {
		Issuer       string        `env:"OIDC_ISSUER" default:"http://127.0.0.1:9999"`
		ClientID     string        `env:"OIDC_CLIENT_ID" default:"keelson"`
		ClientSecret secret.String `env:"OIDC_CLIENT_SECRET" default:"dev-secret"`
		APIAudience  string        `env:"OIDC_API_AUDIENCE" default:"keelson-api" help:"aud of access tokens for API clients"`
		MaxLifetime  time.Duration `env:"OIDC_MAX_TOKEN_LIFETIME" default:"15m" help:"bearer tokens with exp - iat above this are refused; set the IdP access token lifetime at or below it"`
	}

	Session struct {
		Idle     time.Duration `env:"SESSION_IDLE" default:"8h"`
		Absolute time.Duration `env:"SESSION_ABSOLUTE" default:"168h"`
	}

	Otel struct {
		ServiceName string  `env:"OTEL_SERVICE_NAME" default:"keelson"`
		Endpoint    string  `env:"OTEL_EXPORTER_OTLP_ENDPOINT" help:"OTLP/HTTP collector URL; empty writes the wide event to the log"`
		SampleRatio float64 `env:"OTEL_SAMPLE_RATIO" default:"1"`
	}

	Limits mux.Limits `env:"-"`

	WebhookSecret secret.String `env:"WEBHOOK_SECRET" help:"enables POST /hooks/demo"`
	AppKey        secret.String `env:"APP_KEY" default:"6465762d6f6e6c792d6170702d6b65792d646f2d6e6f742d7573652d68657265" help:"64 hex characters; seals webhook secrets and signs MCP confirmations"`

	LLM struct {
		Provider string        `env:"LLM_PROVIDER" default:"none" help:"openai (any OpenAI-compatible server), anthropic, or none to turn agent runs off"`
		BaseURL  string        `env:"LLM_BASE_URL" help:"model server base URL; empty uses the provider's public API"`
		APIKey   secret.String `env:"LLM_API_KEY"`
		Model    string        `env:"LLM_MODEL"`
		Timeout  time.Duration `env:"LLM_TIMEOUT" default:"120s" help:"one model call"`

		PriceInput     float64 `env:"LLM_PRICE_INPUT" default:"0" help:"USD per million input tokens, for run cost"`
		PriceOutput    float64 `env:"LLM_PRICE_OUTPUT" default:"0" help:"USD per million output tokens, for run cost"`
		PriceCacheRead float64 `env:"LLM_PRICE_CACHE_READ" default:"0" help:"USD per million cache-read tokens, for run cost"`
	}

	Agent struct {
		MaxTurns        int           `env:"AGENT_MAX_TURNS" default:"8" help:"model turns per run"`
		MaxToolCalls    int           `env:"AGENT_MAX_TOOL_CALLS" default:"8" help:"tool calls per turn"`
		MaxOutputTokens int           `env:"AGENT_MAX_OUTPUT_TOKENS" default:"2048"`
		ToolTimeout     time.Duration `env:"AGENT_TOOL_TIMEOUT" default:"10s"`
		ContextTokens   int           `env:"AGENT_CONTEXT_TOKENS" default:"24000" help:"estimated history size that starts compaction"`
		KeepTurns       int           `env:"AGENT_KEEP_TURNS" default:"4" help:"recent turns that compaction never touches"`
	}

	Shutdown struct {
		DrainDelay time.Duration `env:"SHUTDOWN_DRAIN_DELAY" default:"3s"`
		Timeout    time.Duration `env:"SHUTDOWN_TIMEOUT" default:"20s"`
	}
}

// trustedProxies parses TRUSTED_PROXIES. The word cloudflare stands for
// Cloudflare's published ranges and can sit next to CIDRs.
func (c *Config) trustedProxies() ([]netip.Prefix, error) {
	var out []netip.Prefix
	for s := range strings.SplitSeq(c.Web.TrustedProxies, ",") {
		s = strings.TrimSpace(s)
		switch s {
		case "":
		case "cloudflare":
			out = append(out, mid.CloudflareRanges()...)
		default:
			p, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, errors.New("TRUSTED_PROXIES must be CIDRs or cloudflare, separated by commas")
			}
			out = append(out, p.Masked())
		}
	}
	return out, nil
}

// devAppKey is the APP_KEY default. Production refuses it.
const devAppKey = "6465762d6f6e6c792d6170702d6b65792d646f2d6e6f742d7573652d68657265"

// The dev runtime URL is the DATABASE_URL default outside production. The
// dev owner URL pairs with it only.
var (
	devRoles       = sqldb.RolesOf(sqldb.DevDatabase)
	devDatabaseURL = sqldb.DevURL(devRoles.App)
	devMigrateURL  = sqldb.DevURL(devRoles.Owner)
)

// fillDevDefaults sets the defaults that follow other settings. Production
// has no such defaults: it must set each one.
func (c *Config) fillDevDefaults() {
	if c.Env == "production" {
		return
	}
	if c.DB.URL.IsZero() {
		c.DB.URL = secret.New(devDatabaseURL)
	}
	if c.Web.PublicOrigin == "" {
		c.Web.PublicOrigin = "http://localhost:" + strconv.Itoa(c.Web.Port)
	}
}

// migrateURL is the URL that migrates outside production. Any DATABASE_URL
// other than the dev default migrates as itself, so an image started with
// only DATABASE_URL set migrates an empty database and turns ready.
func (c *Config) migrateURL() string {
	switch {
	case c.DB.MigrateURL.Reveal() != "":
		return c.DB.MigrateURL.Reveal()
	case c.DB.URL.Reveal() == devDatabaseURL:
		return devMigrateURL
	}
	return c.DB.URL.Reveal()
}

// Validate refuses unsafe settings in production. Each default above works
// on a laptop and is wrong on a server, so production must override it.
func (c *Config) Validate() error {
	c.Limits = mux.Limits{
		IPPerSecond: 20, IPBurst: 60,
		SignInPerSecond: 0.2, SignInBurst: 10,
		AccountPerSecond: 10, AccountBurst: 40,
		ClientPerSecond: 5, ClientBurst: 20,
		ActiveAgentRuns: 20,
	}

	var errs []error
	if c.Web.RequestTimeout <= 0 || c.Web.RequestTimeout > c.Web.WriteTimeout {
		errs = append(errs, errors.New("REQUEST_TIMEOUT must be above 0 and at most WRITE_TIMEOUT, or the answer cannot be written"))
	}
	if c.Shutdown.DrainDelay+c.Shutdown.Timeout >= 30*time.Second {
		errs = append(errs, errors.New("SHUTDOWN_DRAIN_DELAY + SHUTDOWN_TIMEOUT must stay under Kamal stop_timeout (30s)"))
	}
	if k, err := hex.DecodeString(c.AppKey.Reveal()); err != nil || len(k) < 32 {
		errs = append(errs, errors.New("APP_KEY must be at least 64 hex characters (32 bytes)"))
	}
	if slices.Contains(c.Web.CORSOrigins, "*") {
		errs = append(errs, errors.New("CORS_ORIGINS must list exact origins, never *"))
	}
	if _, err := c.trustedProxies(); err != nil {
		errs = append(errs, err)
	}
	switch c.LLM.Provider {
	case "none":
	case "openai", "anthropic":
		if c.LLM.Model == "" {
			errs = append(errs, errors.New("LLM_MODEL is required when LLM_PROVIDER is set"))
		}
		if c.Agent.MaxTurns < 1 || c.Agent.MaxToolCalls < 1 || c.Agent.MaxOutputTokens < 1 {
			errs = append(errs, errors.New("AGENT_MAX_TURNS, AGENT_MAX_TOOL_CALLS and AGENT_MAX_OUTPUT_TOKENS must be at least 1"))
		}
	default:
		errs = append(errs, errors.New("LLM_PROVIDER must be openai, anthropic or none"))
	}

	if c.Env != "production" {
		return errors.Join(errs...)
	}

	check := func(bad bool, msg string) {
		if bad {
			errs = append(errs, errors.New(msg))
		}
	}
	check(!strings.HasPrefix(c.Web.PublicOrigin, "https://"), "PUBLIC_ORIGIN must be https in production")
	check(!strings.HasPrefix(c.OIDC.Issuer, "https://"), "OIDC_ISSUER must be https in production")
	check(c.OIDC.ClientSecret.Reveal() == "dev-secret", "OIDC_CLIENT_SECRET still has the dev default")
	errs = append(errs, checkDatabaseURL("DATABASE_URL", c.DB.URL.Reveal())...)
	check(c.DB.MigrateURL.Reveal() != "", "MIGRATE_DATABASE_URL must be empty for the server in production: the deploy migrates before the server starts")
	check(c.AppKey.Reveal() == devAppKey, "APP_KEY still has the dev default")
	check(c.GitSHA == "dev", "GIT_SHA must be the commit SHA in production")
	check(c.Web.ClientIPHeader == "", "CLIENT_IP_HEADER must be set behind the proxy, or every client shares one rate limit")
	check(!privateAddr(c.Web.DebugAddr), "DEBUG_ADDR must be loopback or a private address")
	check(c.LLM.Provider != "none" && !safeModelURL(c.LLM.BaseURL), "LLM_BASE_URL must be https, or http only to a private address")

	return errors.Join(errs...)
}

// wellKnownPasswords are the first passwords a scanner tries. A dev password
// is the role name, which checkDatabaseURL refuses on its own.
var wellKnownPasswords = []string{"", "postgres", "password", "admin", "root", "secret", "changeme"}

// checkDatabaseURL refuses a production database URL with an empty or
// well-known password, or without verified TLS. sslmode=require encrypts but
// accepts any certificate, so it is the floor only when no root certificate
// is set. With sslrootcert, verify-full is required. The errors never hold
// the URL, which holds the password.
func checkDatabaseURL(name, raw string) (errs []error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.User == nil {
		return []error{errors.New(name + " must be a postgres:// URL with a user and password")}
	}
	user := u.User.Username()
	pw, _ := u.User.Password()
	if pw == user || slices.Contains(wellKnownPasswords, strings.ToLower(pw)) {
		errs = append(errs, errors.New(name+" has an empty, default or well-known password"))
	}
	q := u.Query()
	switch mode := q.Get("sslmode"); {
	case q.Get("sslrootcert") != "" && mode != "verify-full":
		errs = append(errs, errors.New(name+" must use sslmode=verify-full when sslrootcert is set"))
	case mode != "verify-full" && mode != "require":
		errs = append(errs, errors.New(name+" must set sslmode=verify-full, or require on a private network"))
	}
	return errs
}

// safeModelURL allows plain http only inside the private network, for a
// model server such as Kronk next to the app. A name without a dot is a
// container on the Docker network.
func safeModelURL(raw string) bool {
	if raw == "" {
		return true
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate() || cgnat.Contains(ip)
	}
	return host == "localhost" || !strings.Contains(host, ".")
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10") // Tailscale addresses

func privateAddr(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host == "localhost"
	}
	return ip.IsLoopback() || ip.IsPrivate()
}
