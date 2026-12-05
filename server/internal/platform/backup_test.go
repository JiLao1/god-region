package platform

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestVacuumIntoProducesUsableSnapshot proves the backup strategy the contract
// mandates (a consistent snapshot rather than copying a live WAL file) works
// with the pure-Go driver.
func TestVacuumIntoProducesUsableSnapshot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "live.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := db.ExecContext(ctx,
		`INSERT INTO spaces (id, name) VALUES ('sp1','据点')`); err != nil {
		t.Fatalf("insert: %v", err)
	}

	snap := filepath.Join(dir, "snapshot.db")
	if _, err := db.ExecContext(ctx, `VACUUM INTO ?`, snap); err != nil {
		t.Fatalf("vacuum into: %v", err)
	}
	if _, err := os.Stat(snap); err != nil {
		t.Fatalf("snapshot missing: %v", err)
	}

	// The snapshot must be a standalone, readable database.
	restored, err := Open(ctx, snap)
	if err != nil {
		t.Fatalf("open snapshot: %v", err)
	}
	defer restored.Close()

	var name string
	if err := restored.QueryRowContext(ctx,
		`SELECT name FROM spaces WHERE id='sp1'`).Scan(&name); err != nil {
		t.Fatalf("read snapshot: %v", err)
	}
	if name != "据点" {
		t.Fatalf("unexpected name %q", name)
	}

	var integrity string
	if err := restored.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		t.Fatalf("integrity_check: %v", err)
	}
	if integrity != "ok" {
		t.Fatalf("integrity check failed: %q", integrity)
	}
}
