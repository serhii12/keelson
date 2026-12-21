package main

import (
	"bytes"
	"encoding/json/v2"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/serhii12/keelson/business/sdk/dbtest"
)

// lookupOf returns an environment that holds only m.
func lookupOf(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

// unreachable points every database setting at a port where nothing listens,
// so a command that reaches for the database fails fast instead of serving.
func unreachable(extra map[string]string) func(string) (string, bool) {
	m := map[string]string{ //nolint:gosec // fake credentials that must never reach the output
		"DATABASE_URL":         "postgres://keelson_app:runtime-pass-9f3@127.0.0.1:1/keelson?sslmode=disable&connect_timeout=1",
		"MIGRATE_DATABASE_URL": "postgres://keelson_owner:owner-pass-7c1@127.0.0.1:1/keelson?sslmode=disable&connect_timeout=1",
		"OIDC_ISSUER":          "http://127.0.0.1:1",
		"PORT":                 "0",
		"DEBUG_ADDR":           "127.0.0.1:0",
	}
	maps.Copy(m, extra)
	return lookupOf(m)
}

func runCLI(t *testing.T, lookup func(string) (string, bool), args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli(t.Context(), args, &out, &errOut, lookup)
	return code, out.String(), errOut.String()
}

func TestOnlyServeStartsTheServer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		args []string
		want int
	}{
		{[]string{"help"}, exitOK},
		{[]string{"--help"}, exitOK},
		{[]string{"help", "doctor"}, exitOK},
		{[]string{"doctor", "--help"}, exitOK},
		{[]string{"nope"}, exitUsage},
		{[]string{"help", "nope"}, exitUsage},
		{[]string{"--bogus"}, exitUsage},
		{[]string{"routes", "extra"}, exitUsage},
		{[]string{"call"}, exitUsage},
	}
	for _, c := range cases {
		code, stdout, stderr := runCLI(t, unreachable(nil), c.args...)
		if code != c.want {
			t.Errorf("app %s: exit %d, want %d\nstdout: %s\nstderr: %s", strings.Join(c.args, " "), code, c.want, stdout, stderr)
		}
		if strings.Contains(stdout, "api listening") || strings.Contains(stderr, "api listening") {
			t.Errorf("app %s started the server", strings.Join(c.args, " "))
		}
	}
}

func TestUsageErrorsCarryCodeAndHintAsJSON(t *testing.T) {
	t.Parallel()
	code, _, stderr := runCLI(t, unreachable(nil), "nope", "--json")
	if code != exitUsage {
		t.Fatalf("exit %d, want %d", code, exitUsage)
	}
	var e cliError
	if err := json.Unmarshal([]byte(stderr), &e); err != nil || e.Code != "invalid_argument" || e.Hint == "" {
		t.Fatalf("stderr is not one JSON error with code and hint: %v %q", err, stderr)
	}
}

func TestDoctorFailsNotReadyAndPrintsNamesNeverValues(t *testing.T) {
	t.Parallel()
	code, stdout, stderr := runCLI(t, unreachable(map[string]string{"APP_KEY": "short-key-value-zz"}), "doctor", "--json")
	if code != exitNotReady {
		t.Fatalf("exit %d, want %d\n%s", code, exitNotReady, stderr)
	}
	var rep doctorReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("stdout is not the JSON report: %v\n%s", err, stdout)
	}
	status := map[string]string{}
	for _, c := range rep.Checks {
		status[c.Name] = c.Status
		if c.Status == statusFail && c.Fix == "" {
			t.Errorf("failed check %s has no fix line", c.Name)
		}
	}
	if rep.OK || status["database"] != statusFail || status["config"] != statusFail || status["oidc"] != statusWarn {
		t.Errorf("checks = %v, ok = %v; want database and config to fail and oidc to warn", status, rep.OK)
	}
	for _, secret := range []string{"runtime-pass-9f3", "owner-pass-7c1", "short-key-value-zz"} {
		if strings.Contains(stdout+stderr, secret) {
			t.Errorf("doctor printed the value %q", secret)
		}
	}
}

func TestSeedIsRefusedInProduction(t *testing.T) {
	t.Parallel()
	code, _, stderr := runCLI(t, unreachable(map[string]string{"APP_ENV": "production"}), "seed", "--json")
	var e cliError
	if err := json.Unmarshal([]byte(stderr), &e); err != nil {
		t.Fatal(err, stderr)
	}
	if code != exitFailure || e.Code != "permission_denied" {
		t.Fatalf("exit %d code %q, want %d permission_denied before any database call", code, e.Code, exitFailure)
	}
}

func TestProductionMigrateRefusesAnOwnerURLWithoutTLS(t *testing.T) {
	t.Parallel()
	for name, url := range map[string]string{ //nolint:gosec // fake credentials that must never reach the output
		"tls off":  "postgres://keelson_owner:owner-pass-7c1@127.0.0.1:1/keelson?sslmode=disable&connect_timeout=1",
		"no owner": "",
	} {
		code, _, stderr := runCLI(t, unreachable(map[string]string{"APP_ENV": "production", "MIGRATE_DATABASE_URL": url}), "migrate", "--json")
		var e cliError
		if err := json.Unmarshal([]byte(stderr), &e); err != nil {
			t.Fatal(name, err, stderr)
		}
		if code != exitFailure || e.Code != "invalid_argument" {
			t.Errorf("%s: exit %d code %q, want %d invalid_argument before any database call", name, code, e.Code, exitFailure)
		}
		if strings.Contains(stderr, "owner-pass-7c1") {
			t.Errorf("%s: the error leaks the password", name)
		}
	}
}

func TestSeedTwiceAddsNothingTheSecondTime(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	const issuer = "http://127.0.0.1:9999"

	first, err := seed(t.Context(), db.Pool, issuer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Created) != 2+len(seedProjects) {
		t.Fatalf("first run created %v", first.Created)
	}
	plan, err := seed(t.Context(), db.Pool, issuer, true)
	if err != nil {
		t.Fatal(err)
	}
	second, err := seed(t.Context(), db.Pool, issuer, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Created) != 0 || len(second.Created) != 0 {
		t.Fatalf("a second run must add nothing: dry run %v, run %v", plan.Created, second.Created)
	}
}

func TestCLIDocListsEveryCommand(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("../../../docs/cli.md")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range commands() {
		if !strings.Contains(string(data), "`app "+c.name) {
			t.Errorf("docs/cli.md does not list app %s", c.name)
		}
	}
}
