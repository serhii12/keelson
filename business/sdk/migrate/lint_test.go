package migrate_test

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/migrate"
)

// Old and new containers overlap during a deploy, so old code must keep
// working on the new schema. A policy or RLS change is here too, because it
// can open a tenant's rows.
var destructive = regexp.MustCompile(`(?is)\b(` +
	`DROP\s+(TABLE|COLUMN|INDEX|CONSTRAINT|VIEW|MATERIALIZED\s+VIEW|TYPE|DOMAIN|POLICY|SCHEMA|FUNCTION|PROCEDURE|SEQUENCE|TRIGGER|EXTENSION|DEFAULT)` +
	`|RENAME` +
	`|ALTER\s+COLUMN\s+\S+\s+(SET\s+DATA\s+)?TYPE` +
	`|SET\s+NOT\s+NULL` +
	`|ALTER\s+POLICY` +
	`|(DISABLE|NO\s+FORCE)\s+ROW\s+LEVEL\s+SECURITY` +
	`|TRUNCATE` +
	`)\b`)

func TestMigrationsAreExpandOnly(t *testing.T) {
	t.Parallel()
	files, err := migrate.Files()
	if err != nil {
		t.Fatal(err)
	}

	for _, f := range files {
		for _, st := range statements(f.SQL) {
			if m := destructive.FindString(st.body); m != "" && !strings.Contains(st.comments, "-- contract:") {
				t.Errorf("%s: destructive statement %q needs a '-- contract: <release that stopped using it>' line right above it",
					f.Name, m)
			}
		}
		if strings.Contains(strings.ToUpper(stripComments(f.SQL)), "CONCURRENTLY") && !strings.Contains(f.SQL, "-- migrate:no-transaction") {
			t.Errorf("%s: CREATE INDEX CONCURRENTLY cannot run in a transaction; add '-- migrate:no-transaction'", f.Name)
		}
	}
}

func TestContractMarkerCoversOnlyItsOwnStatement(t *testing.T) {
	t.Parallel()
	sql := "-- contract: v1.4 stopped reading old_name\nALTER TABLE projects DROP COLUMN old_name;\n\n" +
		"ALTER TABLE projects RENAME name TO title;\nCREATE FUNCTION f() RETURNS int AS $$ SELECT 1; $$ LANGUAGE sql;\n"
	var flagged []string
	for _, st := range statements(sql) {
		if m := destructive.FindString(st.body); m != "" && !strings.Contains(st.comments, "-- contract:") {
			flagged = append(flagged, m)
		}
	}
	if len(flagged) != 1 || flagged[0] != "RENAME" {
		t.Fatalf("flagged %q; want only the RENAME, which has no marker of its own", flagged)
	}
}

var dollarTag = regexp.MustCompile(`^\$\w*\$`)

// statement is one SQL statement with the comment lines right above it.
type statement struct {
	comments, body string
}

// statements splits sql on semicolons outside quotes, dollar quotes and
// comments.
func statements(sql string) []statement {
	var out []statement
	var comments, body strings.Builder
	flush := func() {
		if strings.TrimSpace(body.String()) != "" {
			out = append(out, statement{comments: comments.String(), body: body.String()})
		}
		comments.Reset()
		body.Reset()
	}
	for i := 0; i < len(sql); i++ {
		switch {
		case strings.HasPrefix(sql[i:], "--"):
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql) - i
			}
			if strings.TrimSpace(body.String()) == "" {
				comments.WriteString(sql[i:i+end] + "\n")
			}
			i += end
		case sql[i] == '\'':
			end := strings.IndexByte(sql[i+1:], '\'')
			if end < 0 {
				end = len(sql) - i - 1
			}
			body.WriteString(sql[i : i+end+2])
			i += end + 1
		case sql[i] == '$':
			tag := dollarTag.FindString(sql[i:])
			if tag == "" {
				body.WriteString(sql[i : i+1])
				continue
			}
			end := strings.Index(sql[i+len(tag):], tag)
			if end < 0 {
				end = len(sql) - i - len(tag)
			}
			body.WriteString(sql[i : i+len(tag)+end])
			i += len(tag) + end + len(tag) - 1
		case sql[i] == ';':
			flush()
		case sql[i] == '\n' && strings.TrimSpace(body.String()) == "" && comments.Len() > 0:
			comments.Reset() // a blank line ends a comment block
		default:
			body.WriteString(sql[i : i+1])
		}
	}
	flush()
	return out
}

var globalTables = map[string]string{
	"tenants":           "the tenant list itself",
	"users":             "a person can belong to many tenants",
	"sessions":          "carries the active tenant_id column; looked up by token hash before a tenant is known",
	"login_states":      "exists before sign-in, so no tenant exists yet",
	"webhook_events":    "dedupe by provider event id across the platform",
	"schema_migrations": "the migrator's own record",
}

// indexExempt lists indexes on tenant tables that do not start with
// tenant_id. Each one serves a query that runs across tenants.
var indexExempt = map[string]string{
	"jobs_claim_idx":              "the worker finds due jobs of every tenant",
	"jobs_running_idx":            "the reaper finds stuck jobs of every tenant",
	"jobs_kind_scheduled_for_key": "one row per cron slot; platform slots have no tenant",
	"memberships_user_idx":        "sign-in lists one person's tenants before a tenant is known",
}

// TestTenantColumnOnEveryTable reads the migrated catalog, so schema-qualified,
// quoted, UNLOGGED and CREATE TABLE AS tables are all seen, and only a column
// named exactly tenant_id counts.
func TestTenantColumnOnEveryTable(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	rows, err := db.Owner.Query(ctx, `SELECT c.relname,
			EXISTS (SELECT 1 FROM pg_attribute a WHERE a.attrelid = c.oid AND a.attname = 'tenant_id' AND NOT a.attisdropped)
		FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg_toast%'`)
	if err != nil {
		t.Fatal(err)
	}
	type table struct {
		name   string
		tenant bool
	}
	tables, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (table, error) {
		var x table
		return x, r.Scan(&x.name, &x.tenant)
	})
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, tb := range tables {
		seen[tb.name] = true
		if _, global := globalTables[tb.name]; !global && !tb.tenant {
			t.Errorf("table %s has no tenant_id; add it or list the table in globalTables with a reason", tb.name)
		}
	}
	for name := range globalTables {
		if !seen[name] {
			t.Errorf("globalTables lists %s, which no migration creates; remove it", name)
		}
	}
}

func TestTenantTableIndexesStartWithTenantID(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()
	rows, err := db.Owner.Query(ctx, `SELECT c.relname, i.relname, x.indisprimary, a.attname
		FROM pg_index x
		JOIN pg_class i ON i.oid = x.indexrelid
		JOIN pg_class c ON c.oid = x.indrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		LEFT JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum = x.indkey[0]
		WHERE n.nspname = 'public'
		  AND EXISTS (SELECT 1 FROM pg_attribute t WHERE t.attrelid = c.oid AND t.attname = 'tenant_id' AND NOT t.attisdropped)`)
	if err != nil {
		t.Fatal(err)
	}
	type index struct {
		table, name string
		primary     bool
		first       *string
	}
	indexes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (index, error) {
		var x index
		return x, r.Scan(&x.table, &x.name, &x.primary, &x.first)
	})
	if err != nil {
		t.Fatal(err)
	}
	hasTenantIndex := map[string]bool{}
	seen := map[string]bool{}
	for _, ix := range indexes {
		if _, global := globalTables[ix.table]; global {
			continue
		}
		seen[ix.name] = true
		startsWithTenant := ix.first != nil && *ix.first == "tenant_id"
		hasTenantIndex[ix.table] = hasTenantIndex[ix.table] || startsWithTenant
		if _, ok := indexExempt[ix.name]; !ok && !startsWithTenant && !ix.primary {
			t.Errorf("index %s on %s does not start with tenant_id; lead with tenant_id or list it in indexExempt with a reason", ix.name, ix.table)
		}
	}
	for table, ok := range hasTenantIndex {
		if !ok {
			t.Errorf("table %s has no index that starts with tenant_id", table)
		}
	}
	for name := range indexExempt {
		if !seen[name] {
			t.Errorf("indexExempt lists %s, which does not exist; remove it", name)
		}
	}
}

func stripComments(sql string) string {
	var b strings.Builder
	for line := range strings.Lines(sql) {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i] + "\n"
		}
		b.WriteString(line)
	}
	return b.String()
}
