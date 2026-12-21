package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"go/version"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/serhii12/keelson/business/sdk/migrate"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

// Check statuses. Only fail makes doctor exit with exitNotReady.
const (
	statusOK   = "ok"
	statusWarn = "warn"
	statusFail = "fail"
	statusSkip = "skip"
)

// check is one doctor result. Fix is the command or setting that clears it.
type check struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Fix     string `json:"fix,omitempty"`
}

type doctorReport struct {
	OK     bool    `json:"ok"`
	Checks []check `json:"checks"`
}

func doctorFlags(*flag.FlagSet) func(env) error {
	return func(e env) error {
		if err := noArgs(e); err != nil {
			return err
		}
		cfg, err := loadConfig(e.lookup)
		if err != nil {
			return err
		}
		rep := doctor(e.ctx, cfg, e.lookup)
		if err := emit(e, rep, func(w io.Writer) error {
			for _, c := range rep.Checks {
				if _, err := fmt.Fprintf(w, "%-5s %-11s %s\n", c.Status, c.Name, c.Message); err != nil {
					return err
				}
				if c.Fix != "" && c.Status != statusOK {
					if _, err := fmt.Fprintf(w, "%-17s fix: %s\n", "", c.Fix); err != nil {
						return err
					}
				}
			}
			return nil
		}); err != nil {
			return err
		}
		if !rep.OK {
			return &cliError{Code: "not_ready", Message: "At least one doctor check failed.", Hint: "Apply the fix line of each failed check, then run app doctor again.", exit: exitNotReady}
		}
		return nil
	}
}

func doctor(ctx context.Context, cfg Config, lookup func(string) (string, bool)) doctorReport {
	checks := []check{goToolchain(ctx), configCheck(cfg, lookup)}
	checks = append(checks, databaseChecks(ctx, cfg)...)
	checks = append(checks, oidcCheck(ctx, cfg), llmCheck(cfg), webCheck(), portsCheck(ctx, cfg))
	return doctorReport{
		OK:     !slices.ContainsFunc(checks, func(c check) bool { return c.Status == statusFail }),
		Checks: checks,
	}
}

// goToolchain compares the go command on PATH with the toolchain line of
// go.mod. Outside a source checkout there is nothing to build, so it skips.
func goToolchain(ctx context.Context) check {
	c := check{Name: "go"}
	want, err := toolchainOf("go.mod")
	if err != nil {
		c.Status, c.Message = statusSkip, "No go.mod in this directory, so this is not a source checkout."
		return c
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "go", "env", "GOVERSION").Output()
	if err != nil {
		c.Status, c.Message = statusFail, "The go command is not on PATH."
		c.Fix = "Install Go 1.21 or later from https://go.dev/dl/; it downloads " + want + " by itself."
		return c
	}
	have := strings.TrimSpace(string(out))
	if version.Compare(have, want) < 0 {
		c.Status, c.Message = statusFail, "go is "+have+"; go.mod needs "+want+"."
		c.Fix = "export GOTOOLCHAIN=" + want
		return c
	}
	c.Status, c.Message = statusOK, have
	return c
}

func toolchainOf(path string) (string, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the caller passes the constant "go.mod"
	if err != nil {
		return "", err
	}
	goLine := ""
	for line := range strings.Lines(string(data)) {
		fields := strings.Fields(line)
		switch {
		case len(fields) == 2 && fields[0] == "toolchain":
			return fields[1], nil
		case len(fields) == 2 && fields[0] == "go":
			goLine = "go" + fields[1]
		}
	}
	if goLine == "" {
		return "", errors.New("go.mod has no go line")
	}
	return goLine, nil
}

// requiredInProduction are the settings whose dev default production refuses.
var requiredInProduction = []string{"DATABASE_URL", "APP_KEY", "OIDC_ISSUER", "OIDC_CLIENT_SECRET", "PUBLIC_ORIGIN", "CLIENT_IP_HEADER"}

// configCheck names settings only. It never prints a value.
func configCheck(cfg Config, lookup func(string) (string, bool)) check {
	c := check{Name: "config"}
	var missing []string
	if cfg.Env == "production" {
		for _, name := range requiredInProduction {
			if v, ok := lookup(name); !ok || v == "" {
				missing = append(missing, name)
			}
		}
	}
	err := cfg.Validate()
	switch {
	case len(missing) > 0:
		c.Status, c.Message = statusFail, "Production needs these settings: "+strings.Join(missing, ", ")+"."
		c.Fix = "Set them in the deploy secrets. docs/deploy.md lists each one."
	case err != nil:
		c.Status, c.Message = statusFail, strings.ReplaceAll(err.Error(), "\n", " ")
		c.Fix = "Change the settings named above. Run app help serve to list every setting."
	default:
		c.Status, c.Message = statusOK, "APP_ENV is "+cfg.Env+"."
	}
	return c
}

func databaseChecks(ctx context.Context, cfg Config) []check {
	db := check{Name: "database"}
	role := check{Name: "db-role"}
	mig := check{Name: "migrations"}

	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	pool, err := openDB(ctx, cfg.DB.URL.Reveal(), "DATABASE_URL")
	if err != nil {
		db.Status, db.Message, db.Fix = statusFail, err.Error(), "Run make setup, or start Postgres with make dev-db."
		role.Status, role.Message = statusSkip, "No database."
		mig.Status, mig.Message = statusSkip, "No database."
		return []check{db, role, mig}
	}
	defer pool.Close()
	db.Status, db.Message = statusOK, "Postgres at DATABASE_URL ("+dbTarget(cfg.DB.URL.Reveal())+") answered."

	r, err := sqldb.CurrentRole(ctx, pool)
	switch {
	case err != nil:
		role.Status, role.Message = statusFail, "Cannot read the role: "+err.Error()
	case r.Superuser || r.BypassRLS:
		role.Status, role.Message = statusFail, "The runtime role "+r.Name+" bypasses Row-Level Security, so tenants can read each other's rows."
		role.Fix = "Point DATABASE_URL at the <db>_app role that make setup creates from it."
	default:
		role.Status, role.Message = statusOK, "The runtime role "+r.Name+" is not a superuser and has NOBYPASSRLS."
	}

	pending, err := migrate.Pending(ctx, pool)
	switch {
	case err != nil:
		mig.Status, mig.Message, mig.Fix = statusFail, err.Error(), "Add a new migration instead of changing an applied one."
	case len(pending) > 0:
		names := make([]string, 0, len(pending))
		for _, f := range pending {
			names = append(names, f.Name)
		}
		mig.Status, mig.Message, mig.Fix = statusFail, strconv.Itoa(len(pending))+" pending: "+strings.Join(names, ", "), "bin/app migrate"
	default:
		mig.Status, mig.Message = statusOK, "Every migration is applied."
	}
	return []check{db, role, mig}
}

// oidcCheck only warns: the API, jobs and MCP discovery work without the
// identity provider, and sign-in recovers when it comes back.
func oidcCheck(ctx context.Context, cfg Config) check {
	c := check{Name: "oidc"}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	url := strings.TrimSuffix(cfg.OIDC.Issuer, "/") + "/.well-known/openid-configuration"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err == nil {
		var resp *http.Response
		if resp, err = http.DefaultClient.Do(req); err == nil {
			err = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				err = errors.New(resp.Status)
			}
		}
	}
	if err != nil {
		c.Status, c.Message = statusWarn, "OIDC_ISSUER discovery failed, so sign-in is off until it answers."
		c.Fix = "In development run make fakeidp. Else set OIDC_ISSUER to your identity provider."
		return c
	}
	c.Status, c.Message = statusOK, "OIDC_ISSUER discovery answered."
	return c
}

func llmCheck(cfg Config) check {
	c := check{Name: "llm"}
	if cfg.LLM.Provider == "none" {
		c.Status, c.Message = statusWarn, "LLM_PROVIDER is none, so agent runs are off. Everything else works."
		c.Fix = "Set LLM_PROVIDER, LLM_MODEL and LLM_API_KEY, or LLM_BASE_URL for a local model server."
		return c
	}
	c.Status, c.Message = statusOK, "Provider "+cfg.LLM.Provider+", model "+cfg.LLM.Model+"."
	return c
}

func webCheck() check {
	c := check{Name: "web"}
	if webDist == nil {
		c.Status, c.Message = statusSkip, "Backend only: this binary has no web app."
		return c
	}
	if _, err := fs.Stat(webDist, "index.html"); err != nil {
		c.Status, c.Message = statusFail, "The web app is not built into this binary."
		c.Fix = "make web, then build or run the app again."
		return c
	}
	c.Status, c.Message = statusOK, "The web app is built into this binary."
	return c
}

// portsCheck only warns: the port can be taken by this app itself.
func portsCheck(ctx context.Context, cfg Config) check {
	c := check{Name: "ports"}
	addrs := []string{net.JoinHostPort(cfg.Web.Host, strconv.Itoa(cfg.Web.Port)), cfg.Web.DebugAddr}
	var busy []string
	for _, a := range addrs {
		var lc net.ListenConfig
		l, err := lc.Listen(ctx, "tcp", a)
		if err == nil {
			err = l.Close()
		}
		if err != nil {
			busy = append(busy, a)
		}
	}
	if len(busy) > 0 {
		c.Status, c.Message = statusWarn, "In use: "+strings.Join(busy, ", ")+". app serve fails unless this app holds them."
		c.Fix = "Stop the other process, or set PORT and DEBUG_ADDR."
		return c
	}
	c.Status, c.Message = statusOK, "Free: "+strings.Join(addrs, ", ")+"."
	return c
}
