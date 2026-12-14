package store_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Ardoger/dailyworktime/internal/store"
)

// schemaPool returns a pool whose search_path is a fresh schema, dropped when
// the test ends: the test database is shared, so nothing lands in public.
func schemaPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	ctx := context.Background()

	admin, err := store.Connect(ctx, url)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(admin.Close)

	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	schema := "dwt_test_" + hex.EncodeToString(buf)
	ident := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		t.Fatalf("create schema: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(context.Background(), "DROP SCHEMA "+ident+" CASCADE"); err != nil {
			t.Errorf("drop schema %s: %v", schema, err)
		}
	})

	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := store.NewPoolFromConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Registered after the schema cleanup, so it runs first: no open
	// connection holds the schema while it is dropped.
	t.Cleanup(pool.Close)
	return pool
}

func TestMigrateInOwnSchema(t *testing.T) {
	pool := schemaPool(t)
	ctx := context.Background()

	before, err := store.Status(ctx, pool)
	if err != nil {
		t.Fatalf("status before: %v", err)
	}
	if len(before) == 0 {
		t.Fatal("no embedded migrations")
	}
	for _, s := range before {
		if s.Applied {
			t.Errorf("migration %d applied before Migrate", s.Version)
		}
	}

	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// A second run is a no-op.
	if err := store.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate again: %v", err)
	}

	after, err := store.Status(ctx, pool)
	if err != nil {
		t.Fatalf("status after: %v", err)
	}
	for _, s := range after {
		if !s.Applied {
			t.Errorf("migration %d (%s) not applied", s.Version, s.Source)
		}
	}

	var schema string
	if err := pool.QueryRow(ctx, "SELECT table_schema FROM information_schema.tables WHERE table_name = 'settings' AND table_schema = current_schema()").Scan(&schema); err != nil {
		t.Fatalf("settings table not in the test schema: %v", err)
	}
	// River's queue is part of the same migration run, in the same schema.
	for _, table := range []string{"river_job", "river_migration", "uploads"} {
		if err := pool.QueryRow(ctx, "SELECT table_schema FROM information_schema.tables WHERE table_name = $1 AND table_schema = current_schema()", table).Scan(&schema); err != nil {
			t.Errorf("%s table not in the test schema: %v", table, err)
		}
	}

	// The default timezone is seeded by Migrate; a probe key checks writes.
	if _, err := pool.Exec(ctx, "INSERT INTO settings (key, value) VALUES ($1, $2)", "probe", `"America/Mexico_City"`); err != nil {
		t.Fatalf("insert setting: %v", err)
	}
	var got string
	if err := pool.QueryRow(ctx, "SELECT value #>> '{}' FROM settings WHERE key = $1", "probe").Scan(&got); err != nil || got != "America/Mexico_City" {
		t.Errorf("setting = %q, %v", got, err)
	}
}

func TestNewPoolRejectsBadURLWithoutEchoingIt(t *testing.T) {
	_, err := store.NewPool(context.Background(), "postgres://u:s3cret@host:notaport/db")
	if err == nil {
		t.Fatal("bad URL accepted")
	}
	if got := err.Error(); got != "invalid database URL" {
		t.Errorf("error = %q", got)
	}
}
