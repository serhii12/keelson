package migrate_test

import (
	"context"
	"sync"
	"testing"

	"github.com/serhii12/keelson/business/sdk/dbtest"
	"github.com/serhii12/keelson/business/sdk/migrate"
)

func TestMigrateConcurrentAndIdempotent(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()

	var wg sync.WaitGroup
	results := make([]error, 4)
	for i := range results {
		wg.Go(func() {
			_, results[i] = migrate.Migrate(ctx, db.Owner)
		})
	}
	wg.Wait()

	for _, err := range results {
		if err != nil {
			t.Fatalf("concurrent migrate failed: %v", err)
		}
	}

	n, err := migrate.Migrate(ctx, db.Owner)
	if err != nil || n != 0 {
		t.Fatalf("second run must apply nothing, applied %d, err %v", n, err)
	}
}

func TestCheckRefusesAnOlderSchema(t *testing.T) {
	t.Parallel()
	db := dbtest.New(t)
	ctx := context.Background()

	if err := migrate.Check(ctx, db.Pool); err != nil {
		t.Fatalf("a migrated database must pass: %v", err)
	}
	for _, q := range []string{
		`UPDATE schema_migrations SET checksum = 'edited' WHERE id = 1`,
		`DELETE FROM schema_migrations WHERE id = (SELECT max(id) FROM schema_migrations)`,
	} {
		if _, err := db.Owner.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
		if err := migrate.Check(ctx, db.Pool); err == nil {
			t.Fatalf("after %q the app would serve a schema it was not built for", q)
		}
	}
}
