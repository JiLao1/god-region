package platform

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDDLUpgradeRemovesFoodAndPreservesSharedData(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "upgrade.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	all := migrations
	migrations = nil
	for _, m := range all {
		if m.Version < 8 {
			migrations = append(migrations, m)
		}
	}
	defer func() { migrations = all }()
	if err = Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	seed := []string{
		`INSERT INTO spaces(id,name) VALUES('s','test')`,
		`INSERT INTO users(id,space_id,username_normalized,display_name,password_hash,role,status) VALUES('u','s','u','user','hash','OWNER','ACTIVE')`,
		`INSERT INTO food_options(id,space_id,owner_id,kind,name) VALUES('shop','s','u','SHOP','shop')`,
		`INSERT INTO food_options(id,space_id,owner_id,kind,name,shop_option_id) VALUES('dish','s','u','DISH','dish','shop')`,
		`INSERT INTO food_posts(id,space_id,author_id,type,local_date) VALUES('p','s','u','SHARE','2026-10-28')`,
		`INSERT INTO media_objects(id,space_id,uploaded_by,storage_key,state) VALUES('shared','s','u','shared','READY'),('food-only','s','u','food','READY')`,
		`INSERT INTO media_refs(media_id,entity_type,entity_id,ref_role) VALUES('shared','post','p','image'),('shared','message','m','attachment'),('food-only','post','p','image')`,
		`INSERT INTO chat_rooms(id,space_id) VALUES('r','s')`,
		`INSERT INTO chat_messages(id,room_id,seq,author_id,client_message_id,kind,text) VALUES('m','r',1,'u','c','TEXT','今晚吃饭吗？')`,
	}
	for _, q := range seed {
		if _, err = db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	migrations = all
	if err = Migrate(ctx, db); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, db); err != nil {
		t.Fatal("second migration:", err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND (name LIKE 'food_%' OR name='draw_cards' OR name='meal_gatherings')`).Scan(&n)
	if n != 0 {
		t.Fatal("retired tables remain")
	}
	db.QueryRow(`SELECT COUNT(*) FROM media_refs WHERE media_id='shared' AND entity_type='message'`).Scan(&n)
	if n != 1 {
		t.Fatal("shared chat image lost")
	}
	db.QueryRow(`SELECT COUNT(*) FROM media_refs WHERE media_id='food-only'`).Scan(&n)
	if n != 0 {
		t.Fatal("food image reference retained")
	}
	var text string
	db.QueryRow(`SELECT text FROM chat_messages WHERE id='m'`).Scan(&text)
	if text != "今晚吃饭吗？" {
		t.Fatal("ordinary chat message changed")
	}
	rows, err := db.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	if rows.Next() {
		t.Fatal("upgrade broke a foreign key")
	}
}
