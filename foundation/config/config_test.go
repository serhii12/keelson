package config_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/serhii12/keelson/foundation/config"
	"github.com/serhii12/keelson/foundation/secret"
)

type sample struct {
	Port    int           `env:"PORT" default:"3000" help:"listen port"`
	Timeout time.Duration `env:"TIMEOUT" default:"5s"`
	Origins []string      `env:"ORIGINS"`
	DB      struct {
		URL secret.String `env:"DATABASE_URL" default:"postgres://dev:dev@localhost/dev"`
	}
}

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestParse(t *testing.T) {
	t.Parallel()
	var c sample
	err := config.Parse(nil, &c, env(map[string]string{"PORT": "8080", "ORIGINS": "https://a.test, https://b.test"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Port != 8080 || c.Timeout != 5*time.Second || len(c.Origins) != 2 {
		t.Fatalf("bad parse: %+v", c)
	}
}

func TestParseReportsEveryError(t *testing.T) {
	t.Parallel()
	var c sample
	err := config.Parse(nil, &c, env(map[string]string{"PORT": "x", "TIMEOUT": "y"}))
	if err == nil || !strings.Contains(err.Error(), "PORT") || !strings.Contains(err.Error(), "TIMEOUT") {
		t.Fatalf("want both errors, got %v", err)
	}
}

func TestHelp(t *testing.T) {
	t.Parallel()
	var c sample
	if err := config.Parse([]string{"--help"}, &c, env(nil)); !errors.Is(err, config.ErrHelpWanted) {
		t.Fatalf("want ErrHelpWanted, got %v", err)
	}
	u, err := config.Usage(&c)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(u, "PORT") || strings.Contains(u, "dev:dev") {
		t.Fatalf("bad usage:\n%s", u)
	}
}

func TestDotEnvFillsOnlyWhatTheEnvironmentLeavesUnset(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte("# comment\nDATABASE_URL=postgres://from-file\nPORT=3310\n\nBROKEN LINE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	lookup, err := config.WithDotEnv(path, env(map[string]string{"PORT": "4000"}))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := lookup("PORT"); v != "4000" {
		t.Errorf("PORT = %q, want the process value 4000 to win over the file", v)
	}
	if v, ok := lookup("DATABASE_URL"); !ok || v != "postgres://from-file" {
		t.Errorf("DATABASE_URL = %q, %v; want the file value", v, ok)
	}
	if _, ok := lookup("MISSING"); ok {
		t.Error("a name in neither place was found")
	}
	if _, err := config.WithDotEnv(filepath.Join(t.TempDir(), "none"), env(nil)); err != nil {
		t.Errorf("a missing file must add nothing, got %v", err)
	}
}
