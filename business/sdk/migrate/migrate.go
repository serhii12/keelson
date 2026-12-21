// Package migrate applies embedded, forward-only SQL migrations named
// NNNN_name.sql and refuses a file that changed after it was applied.
package migrate

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// LockKey is the advisory lock the migrator holds.
const LockKey = 727001

//go:embed sql/*.sql
var files embed.FS

// File is one migration.
type File struct {
	ID       int
	Name     string
	SQL      string
	Checksum string
}

// Files returns every embedded migration in order.
func Files() ([]File, error) {
	entries, err := fs.ReadDir(files, "sql")
	if err != nil {
		return nil, err
	}

	var out []File
	for _, e := range entries {
		idStr, _, ok := strings.Cut(e.Name(), "_")
		id, err := strconv.Atoi(idStr)
		if !ok || err != nil {
			return nil, fmt.Errorf("migrate: bad file name %q, want NNNN_name.sql", e.Name())
		}
		data, err := fs.ReadFile(files, "sql/"+e.Name())
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(data)
		out = append(out, File{ID: id, Name: e.Name(), SQL: string(data), Checksum: hex.EncodeToString(sum[:])})
	}

	slices.SortFunc(out, func(a, b File) int { return a.ID - b.ID })
	for i, f := range out {
		if f.ID != i+1 {
			return nil, fmt.Errorf("migrate: ids must be 1..n with no gaps, found %s", f.Name)
		}
	}
	return out, nil
}

// Migrate applies every pending migration and returns how many it applied.
func Migrate(ctx context.Context, pool *pgxpool.Pool) (n int, err error) {
	all, err := Files()
	if err != nil {
		return 0, err
	}

	conn, err := pool.Acquire(ctx)
	if err != nil {
		return 0, fmt.Errorf("migrate: acquire: %w", err)
	}
	defer conn.Release()

	// Containers that start together during a deploy wait here instead of
	// racing. A session lock needs the one dedicated connection.
	if _, err = conn.Exec(ctx, "SELECT pg_advisory_lock($1)", LockKey); err != nil {
		return 0, fmt.Errorf("migrate: lock: %w", err)
	}
	defer func() {
		if _, uerr := conn.Exec(context.WithoutCancel(ctx), "SELECT pg_advisory_unlock($1)", LockKey); uerr != nil && err == nil {
			err = fmt.Errorf("migrate: unlock: %w", uerr)
		}
	}()

	const ddl = `CREATE TABLE IF NOT EXISTS schema_migrations (
		id         integer     PRIMARY KEY,
		name       text        NOT NULL,
		checksum   text        NOT NULL,
		applied_at timestamptz NOT NULL DEFAULT now())`
	if _, err = conn.Exec(ctx, ddl); err != nil {
		return 0, fmt.Errorf("migrate: schema table: %w", err)
	}

	applied := map[int]string{}
	rows, err := conn.Query(ctx, "SELECT id, checksum FROM schema_migrations")
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var sum string
		if scanErr := rows.Scan(&id, &sum); scanErr != nil {
			return 0, scanErr
		}
		applied[id] = sum
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return 0, rowsErr
	}

	for _, f := range all {
		if sum, ok := applied[f.ID]; ok {
			if sum != f.Checksum {
				return n, fmt.Errorf("migrate: %s changed after it was applied; add a new migration instead", f.Name)
			}
			continue
		}
		if err = apply(ctx, conn.Conn(), f); err != nil {
			return n, fmt.Errorf("migrate: %s: %w", f.Name, err)
		}
		n++
	}
	return n, nil
}

// Check returns an error unless every embedded migration is applied with an
// unchanged checksum. The runtime role cannot migrate, so the app calls it
// at startup and refuses to serve an older schema. Newer migrations that
// this binary does not know are fine: they are expand-only, so an older
// binary still works after a rollback.
func Check(ctx context.Context, pool *pgxpool.Pool) error {
	pending, err := Pending(ctx, pool)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return fmt.Errorf("migrate: the database lacks %s, so run the migrations as the owner role first", pending[0].Name)
	}
	return nil
}

// Pending returns the embedded migrations that the database lacks, in
// order. A changed applied file is an error. A database with no
// schema_migrations table lacks every migration.
func Pending(ctx context.Context, pool *pgxpool.Pool) ([]File, error) {
	all, err := Files()
	if err != nil {
		return nil, err
	}
	var exists bool
	if err = pool.QueryRow(ctx, "SELECT to_regclass('schema_migrations') IS NOT NULL").Scan(&exists); err != nil {
		return nil, fmt.Errorf("migrate: pending: %w", err)
	}
	if !exists {
		return all, nil
	}
	rows, err := pool.Query(ctx, "SELECT id, checksum FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("migrate: pending: %w", err)
	}
	applied, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (File, error) {
		var f File
		scanErr := row.Scan(&f.ID, &f.Checksum)
		return f, scanErr
	})
	if err != nil {
		return nil, fmt.Errorf("migrate: pending: %w", err)
	}
	sums := map[int]string{}
	for _, f := range applied {
		sums[f.ID] = f.Checksum
	}
	var pending []File
	for _, f := range all {
		sum, ok := sums[f.ID]
		switch {
		case !ok:
			pending = append(pending, f)
		case sum != f.Checksum:
			return nil, fmt.Errorf("migrate: %s changed after it was applied", f.Name)
		}
	}
	return pending, nil
}

func apply(ctx context.Context, conn *pgx.Conn, f File) error {
	const record = "INSERT INTO schema_migrations (id, name, checksum) VALUES ($1, $2, $3)"

	if strings.Contains(f.SQL, "-- migrate:no-transaction") {
		if _, err := conn.Exec(ctx, f.SQL); err != nil {
			return err
		}
		_, err := conn.Exec(ctx, record, f.ID, f.Name, f.Checksum)
		return err
	}

	return pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, f.SQL); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, record, f.ID, f.Name, f.Checksum)
		return err
	})
}
