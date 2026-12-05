package platform

import (
	"context"
	"path/filepath"
	"testing"
)

func TestFeatureMigrationsApplyCleanly(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	want := []string{
		"media_objects", "media_refs", "sync_events", "idempotency_records",
		"app_releases", "backup_runs",
		"ddl_tasks", "ddl_assignees",
		"chat_rooms", "chat_messages", "message_media", "chat_read_states",
	}
	for _, table := range want {
		var n int
		if err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil {
			t.Fatalf("query %s: %v", table, err)
		}
		if n != 1 {
			t.Errorf("table %s was not created", table)
		}
	}
	// Migration 6 adds a column rather than a table; assert it landed.
	var hasSize int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('app_releases') WHERE name = 'size_bytes'`).Scan(&hasSize); err != nil {
		t.Fatalf("check size_bytes: %v", err)
	}
	if hasSize != 1 {
		t.Error("app_releases.size_bytes was not added")
	}

	// Migration 7 adds the avatar, which is also a column.
	var hasAvatar int
	if err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('users') WHERE name = 'avatar_media_id'`).Scan(&hasAvatar); err != nil {
		t.Fatalf("check avatar_media_id: %v", err)
	}
	if hasAvatar != 1 {
		t.Error("users.avatar_media_id was not added")
	}

	// Run twice to prove idempotence with the new migrations included.
	if err := Migrate(ctx, db); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
}
