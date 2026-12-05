package platform

import (
	"context"
	"path/filepath"
	"testing"
)

func TestPreviewMigrationPreservesStableReleaseAndUserData(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all := migrations
	migrations = nil
	for _, m := range all {
		if m.Version < 9 {
			migrations = append(migrations, m)
		}
	}
	defer func() { migrations = all }()
	if err = Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO spaces(id,name) VALUES('s','test')`,
		`INSERT INTO users(id,space_id,username_normalized,display_name,password_hash,role,status) VALUES('u','s','u','电动车','x','MEMBER','ACTIVE')`,
		`INSERT INTO app_releases(id,version_code,version_name,status,sha256,notes) VALUES('r',16,'0.2.4','PUBLISHED','hash','original notes')`,
	} {
		if _, err = db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	migrations = all
	if err = Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	var channel, notes, sha, name string
	if err = db.QueryRow(`SELECT channel,notes,sha256 FROM app_releases WHERE id='r'`).Scan(&channel, &notes, &sha); err != nil {
		t.Fatal(err)
	}
	if channel != "STABLE" || notes != "original notes" || sha != "hash" {
		t.Fatal("existing release changed")
	}
	if err = db.QueryRow(`SELECT display_name FROM users WHERE id='u'`).Scan(&name); err != nil || name != "电动车" {
		t.Fatal("member data changed")
	}
	var n int
	if err = db.QueryRow(`SELECT COUNT(*) FROM release_recipients`).Scan(&n); err != nil || n != 0 {
		t.Fatal("migration enrolled unexpected recipients")
	}
}
