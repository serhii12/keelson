// Package dbtest gives each test its own migrated Postgres database, with
// the roles, attributes and grants that the server gives an app database.
// The owner role owns the schema and runs the migrations. The app role gets
// DML only, so Row-Level Security applies and cannot be turned off, as in
// production. TEST_DATABASE_URL must be a superuser URL.
package dbtest

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/serhii12/keelson/business/sdk/migrate"
	"github.com/serhii12/keelson/business/sdk/sqldb"
)

var roles = sqldb.RolesOf(sqldb.DevDatabase)

// roleAttrs are the attributes of each role on the server, without the
// connection limits, which parallel test packages would exceed.
var roleAttrs = map[string]string{
	roles.Owner:  "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS",
	roles.App:    "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT",
	roles.Backup: "LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION BYPASSRLS NOINHERIT",
}

var roleOnce sync.Once

// Database is one migrated test database.
type Database struct {
	// Pool logs in as the app role.
	Pool *pgxpool.Pool
	// Owner logs in as the role that owns the schema, for migrations and for
	// tests that must break the schema on purpose.
	Owner *pgxpool.Pool
	URL   string
	Name  string
	admin string
}

// New returns a fresh migrated database that is dropped when the test ends.
func New(t *testing.T) *Database {
	t.Helper()

	admin := os.Getenv("TEST_DATABASE_URL")
	if admin == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("TEST_DATABASE_URL must be set in CI")
		}
		t.Skip("TEST_DATABASE_URL not set; start Postgres with `make dev-db` to run database tests") //nolint:forbidigo // CI fails above; a laptop without Postgres still runs the tests that need no database
	}

	ctx := context.Background()
	adminConn, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatalf("dbtest: connect admin: %v", err)
	}
	defer closeConn(t, adminConn)

	roleOnce.Do(func() { createRoles(t, adminConn) })

	name := "test_" + strings.ToLower(rand.Text()[:16])
	ident := pgx.Identifier{name}.Sanitize()
	if _, err = adminConn.Exec(ctx, "CREATE DATABASE "+ident+" OWNER "+roles.Owner); err != nil {
		t.Fatalf("dbtest: create database: %v", err)
	}
	t.Cleanup(func() { drop(t, admin, ident) })

	u, err := url.Parse(admin)
	if err != nil {
		t.Fatalf("dbtest: parse admin url: %v", err)
	}
	u.Path = "/" + name
	grantConn, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatalf("dbtest: connect admin to %s: %v", name, err)
	}
	defer closeConn(t, grantConn)
	for _, q := range []string{
		"REVOKE ALL ON DATABASE " + ident + " FROM PUBLIC",
		"GRANT CONNECT ON DATABASE " + ident + " TO " + roles.Owner + ", " + roles.App + ", " + roles.Backup,
		"GRANT USAGE ON SCHEMA public TO " + roles.App + ", " + roles.Backup,
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + roles.Owner + " GRANT USAGE ON SCHEMAS TO " + roles.App + ", " + roles.Backup,
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + roles.Owner + " GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO " + roles.App,
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + roles.Owner + " GRANT USAGE, SELECT ON SEQUENCES TO " + roles.App,
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + roles.Owner + " GRANT SELECT ON TABLES TO " + roles.Backup,
		"ALTER DEFAULT PRIVILEGES FOR ROLE " + roles.Owner + " GRANT SELECT ON SEQUENCES TO " + roles.Backup,
	} {
		if _, gerr := grantConn.Exec(ctx, q); gerr != nil {
			t.Fatalf("dbtest: %s: %v", q, gerr)
		}
	}

	u.User = url.UserPassword(roles.Owner, roles.Owner)
	owner, err := sqldb.Open(ctx, sqldb.Config{URL: u.String(), MaxConns: 4})
	if err != nil {
		t.Fatalf("dbtest: open owner: %v", err)
	}
	t.Cleanup(owner.Close)
	if _, err = migrate.Migrate(ctx, owner); err != nil {
		t.Fatalf("dbtest: migrate: %v", err)
	}

	u.User = url.UserPassword(roles.App, roles.App)
	appURL := u.String()
	pool, err := sqldb.Open(ctx, sqldb.Config{URL: appURL, MaxConns: 10})
	if err != nil {
		t.Fatalf("dbtest: open: %v", err)
	}
	t.Cleanup(pool.Close)

	return &Database{Pool: pool, Owner: owner, URL: appURL, Name: name, admin: admin}
}

// createRoles makes the three roles once per process with the server's
// attributes. A role that exists keeps its password: the dev password is
// the role name here and in scripts/setup.sh.
func createRoles(t *testing.T, c *pgx.Conn) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.Exec(ctx, "CREATE ROLE "+pgx.Identifier{sqldb.DevDatabase}.Sanitize()+" NOLOGIN"); err != nil {
		t.Logf("dbtest: create group role: %v", err)
	}
	for _, role := range []string{roles.Owner, roles.App, roles.Backup} {
		ident := pgx.Identifier{role}.Sanitize()
		if _, err := c.Exec(ctx, fmt.Sprintf("CREATE ROLE %s %s PASSWORD '%s'", ident, roleAttrs[role], role)); err != nil {
			t.Logf("dbtest: create role: %v", err)
		}
	}
	if _, err := c.Exec(ctx, "ALTER ROLE "+pgx.Identifier{roles.Backup}.Sanitize()+" SET default_transaction_read_only = on"); err != nil {
		t.Logf("dbtest: backup read only: %v", err)
	}
}

func drop(t *testing.T, admin, ident string) {
	t.Helper()
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Logf("dbtest: connect admin for drop: %v", err)
		return
	}
	defer closeConn(t, c)
	if _, err := c.Exec(ctx, "DROP DATABASE IF EXISTS "+ident+" WITH (FORCE)"); err != nil {
		t.Logf("dbtest: drop database: %v", err)
	}
}

func closeConn(t *testing.T, c *pgx.Conn) {
	t.Helper()
	if err := c.Close(context.Background()); err != nil {
		t.Logf("dbtest: close admin: %v", err)
	}
}

// ReadOnly returns a pool on the database that logs in as the backup role:
// SELECT only, in read-only transactions, as the backup job on the server.
func (d *Database) ReadOnly(t *testing.T) *pgxpool.Pool {
	t.Helper()
	u, err := url.Parse(d.admin)
	if err != nil {
		t.Fatalf("dbtest: parse admin url: %v", err)
	}
	u.Path = "/" + d.Name
	u.User = url.UserPassword(roles.Backup, roles.Backup)
	pool, err := sqldb.Open(t.Context(), sqldb.Config{URL: u.String(), MaxConns: 4})
	if err != nil {
		t.Fatalf("dbtest: open read pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Admin returns a pool on the database that logs in as the superuser in
// TEST_DATABASE_URL. A superuser ignores every policy, so a test can set up
// or inspect rows that no app scope may touch, such as tenantless audit events.
func (d *Database) Admin(t *testing.T) *pgxpool.Pool {
	t.Helper()
	u, err := url.Parse(d.admin)
	if err != nil {
		t.Fatalf("dbtest: parse admin url: %v", err)
	}
	u.Path = "/" + d.Name
	pool, err := sqldb.Open(t.Context(), sqldb.Config{URL: u.String(), MaxConns: 2})
	if err != nil {
		t.Fatalf("dbtest: open admin pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}
