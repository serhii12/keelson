package main

import (
	"maps"
	"strings"
	"testing"

	"github.com/serhii12/keelson/foundation/config"
)

func productionEnv() map[string]string {
	return map[string]string{ //nolint:gosec // fake credentials that Validate must accept
		"APP_ENV":            "production",
		"GIT_SHA":            "0123456789abcdef0123456789abcdef01234567",
		"PUBLIC_ORIGIN":      "https://app.example.test",
		"OIDC_ISSUER":        "https://idp.example.test",
		"OIDC_CLIENT_SECRET": "a-real-client-secret",
		"CLIENT_IP_HEADER":   "CF-Connecting-IP",
		"APP_KEY":            strings.Repeat("ab", 32),
		"DATABASE_URL":       "postgres://keelson_app:Xq9-runtime-pass@platform-db:5432/keelson?sslmode=require",
	}
}

func validate(t *testing.T, change map[string]string) error {
	t.Helper()
	env := productionEnv()
	maps.Copy(env, change)
	var c Config
	if err := config.Parse(nil, &c, func(k string) (string, bool) { v, ok := env[k]; return v, ok }); err != nil {
		t.Fatal(err)
	}
	return c.Validate()
}

func TestProductionRefusesUnsafeDatabaseURLs(t *testing.T) {
	t.Parallel()
	if err := validate(t, nil); err != nil {
		t.Fatalf("a safe production config must pass: %v", err)
	}
	for name, change := range map[string]map[string]string{
		"verify-full-with-root-cert": {"DATABASE_URL": "postgres://keelson_app:Xq9-runtime-pass@db/keelson?sslmode=verify-full&sslrootcert=/run/ca.pem"}, //nolint:gosec // fake credentials
	} {
		if err := validate(t, change); err != nil {
			t.Errorf("%s: a safe config was refused: %v", name, err)
		}
	}

	for _, tc := range []struct {
		name, key, value, want string
	}{
		{"tls-off", "DATABASE_URL", "postgres://keelson_app:Xq9-runtime-pass@db/keelson?sslmode=disable", "DATABASE_URL must set sslmode"},
		{"tls-unset", "DATABASE_URL", "postgres://keelson_app:Xq9-runtime-pass@db/keelson", "DATABASE_URL must set sslmode"},
		{"tls-prefer", "DATABASE_URL", "postgres://keelson_app:Xq9-runtime-pass@db/keelson?sslmode=prefer", "DATABASE_URL must set sslmode"},
		{"root-cert-not-verified", "DATABASE_URL", "postgres://keelson_app:Xq9-runtime-pass@db/keelson?sslmode=require&sslrootcert=/run/ca.pem", "verify-full when sslrootcert"},
		{"postgres-password", "DATABASE_URL", "postgres://postgres:postgres@db/keelson?sslmode=require", "DATABASE_URL has an empty, default or well-known password"},
		{"password-is-user", "DATABASE_URL", "postgres://keelson_app:keelson_app@db/keelson?sslmode=require", "DATABASE_URL has an empty, default or well-known password"},
		{"no-password", "DATABASE_URL", "postgres://keelson_app@db/keelson?sslmode=require", "DATABASE_URL has an empty, default or well-known password"},
		{"word-list-password", "DATABASE_URL", "postgres://keelson_app:Password@db/keelson?sslmode=require", "DATABASE_URL has an empty, default or well-known password"},
		{"keyword-dsn", "DATABASE_URL", "host=db user=keelson_app password=Xq9 sslmode=require", "DATABASE_URL must be a postgres:// URL"},
		{"owner-url-on-server", "MIGRATE_DATABASE_URL", "postgres://keelson_owner:Kz7-owner-pass@db/keelson?sslmode=require", "MIGRATE_DATABASE_URL must be empty for the server"},
	} {
		err := validate(t, map[string]string{tc.key: tc.value})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want an error with %q, got %v", tc.name, tc.want, err)
			continue
		}
		if strings.Contains(err.Error(), "Xq9-runtime-pass") {
			t.Errorf("%s: the error leaks the password", tc.name)
		}
	}
}

func TestOutsideProductionTheServerMigratesWithAnOwnerItCanReach(t *testing.T) {
	t.Parallel()
	const (
		smoke = "postgres://postgres:smoke@localhost:5432/postgres?sslmode=disable" //nolint:gosec // fake credentials
		owner = "postgres://keelson_owner:owner-pass-1@db/keelson?sslmode=disable"  //nolint:gosec // fake credentials
	)
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"laptop defaults", nil, devMigrateURL},
		{"only DATABASE_URL, as the deploy smoke test runs it", map[string]string{"DATABASE_URL": smoke}, smoke},
		{"owner set", map[string]string{"DATABASE_URL": smoke, "MIGRATE_DATABASE_URL": owner}, owner},
	} {
		c, err := loadConfig(lookupOf(tc.env))
		if err != nil {
			t.Fatal(err)
		}
		if got := c.migrateURL(); got != tc.want {
			t.Errorf("%s: migrates with %q, want %q", tc.name, got, tc.want)
		}
	}
}
