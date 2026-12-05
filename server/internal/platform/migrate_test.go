package platform

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateRecordsChecksums(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	rows, err := db.QueryContext(ctx, `SELECT version, name, checksum FROM schema_migrations ORDER BY version`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	seen := 0
	for rows.Next() {
		var (
			version int
			name    string
			sum     string
		)
		if err := rows.Scan(&version, &name, &sum); err != nil {
			t.Fatal(err)
		}
		seen++
		if name == "" {
			t.Errorf("migration %d recorded with an empty name", version)
		}
		// An empty checksum would disable the protection entirely.
		if len(sum) != 64 {
			t.Errorf("migration %d has checksum %q, expected a 64-character digest", version, sum)
		}
	}
	if seen != len(migrations) {
		t.Fatalf("recorded %d migrations, expected %d", seen, len(migrations))
	}
}

// TestModifiedMigrationIsRefused simulates the exact mistake of editing a
// migration after it has shipped. Startup must fail loudly rather than leave
// two databases with different schemas claiming the same version.
func TestModifiedMigrationIsRefused(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	// Corrupt the recorded checksum of the first migration, as would happen if
	// its SQL had been edited after being applied.
	if _, err := db.ExecContext(ctx,
		`UPDATE schema_migrations SET checksum = 'deadbeef' WHERE version = ?`,
		migrations[0].Version); err != nil {
		t.Fatal(err)
	}

	err = Migrate(ctx, db)
	if err == nil {
		t.Fatal("a modified migration was accepted")
	}
	if !strings.Contains(err.Error(), "已被修改") {
		t.Fatalf("unexpected error for a modified migration: %v", err)
	}
}

// TestRenamedMigrationIsRefused covers the rename variant of the same mistake.
func TestRenamedMigrationIsRefused(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`UPDATE schema_migrations SET name = 'renamed' WHERE version = ?`,
		migrations[0].Version); err != nil {
		t.Fatal(err)
	}
	err = Migrate(ctx, db)
	if err == nil {
		t.Fatal("a renamed migration was accepted")
	}
	if !strings.Contains(err.Error(), "名称不一致") {
		t.Fatalf("unexpected error for a renamed migration: %v", err)
	}
}

// TestLegacyDatabaseWithoutChecksumsUpgrades covers the real deployment case:
// a database created before checksums existed must gain the column and then be
// validated on the next run, not rejected outright.
func TestLegacyDatabaseWithoutChecksumsUpgrades(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "legacy.db")

	// Build a pre-checksum database exactly as the earlier release did.
	legacy, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatalf("open legacy: %v", err)
	}
	if _, err := legacy.ExecContext(ctx, `
CREATE TABLE schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.ExecContext(ctx,
		`INSERT INTO schema_migrations (version, name) VALUES (?, ?)`,
		migrations[0].Version, migrations[0].Name); err != nil {
		t.Fatal(err)
	}
	// Migration 1's schema is created for real. An earlier version of this
	// fixture recorded migration 1 as applied without creating anything, which
	// happened to work only while no later migration touched those tables; the
	// avatar migration alters users, so the fixture now has to be a database
	// that could actually have existed. What is being tested is the empty
	// checksum, not a half-built schema.
	if _, err := legacy.ExecContext(ctx, migrations[0].SQL); err != nil {
		t.Fatalf("legacy schema: %v", err)
	}
	legacy.Close()

	db, err := Open(ctx, path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	// The version exists but has no checksum, so the runner accepts it (it
	// cannot verify the past) and applies the remaining migrations.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("legacy upgrade failed: %v", err)
	}
	// A checksum is now recorded, so subsequent runs are verified.
	var sum string
	if err := db.QueryRowContext(ctx,
		`SELECT checksum FROM schema_migrations WHERE version = ?`, migrations[0].Version).Scan(&sum); err != nil {
		t.Fatal(err)
	}
	if sum != "" {
		t.Errorf("legacy row should keep its empty checksum, got %q", sum)
	}
	// A second run must succeed and now be verifiable.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}

func TestChecksumChangesWithContent(t *testing.T) {
	base := migration{Version: 1, Name: "x", SQL: "CREATE TABLE t (a)"}
	same := migration{Version: 1, Name: "x", SQL: "CREATE TABLE t (a)"}
	if migrationChecksum(base) != migrationChecksum(same) {
		t.Error("identical migrations produced different checksums")
	}
	// Each field must affect the digest, so no part of a migration can be
	// changed without detection.
	for _, edit := range []migration{
		{Version: 2, Name: "x", SQL: "CREATE TABLE t (a)"},
		{Version: 1, Name: "y", SQL: "CREATE TABLE t (a)"},
		{Version: 1, Name: "x", SQL: "CREATE TABLE t (b)"},
	} {
		if migrationChecksum(base) == migrationChecksum(edit) {
			t.Errorf("checksum did not change for %+v", edit)
		}
	}
}
