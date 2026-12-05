package platform

// Keep migrations 1–7 byte-for-byte intact for already installed databases.
func init() {
	migrations = append(migrations, migration{
		Version: 8, Name: "replace_food_with_ddl", SQL: `
CREATE TABLE ddl_tasks (
 id TEXT PRIMARY KEY,
 space_id TEXT NOT NULL REFERENCES spaces(id),
 author_id TEXT NOT NULL REFERENCES users(id),
 client_id TEXT NOT NULL,
 request_hash TEXT NOT NULL,
 course_name TEXT NOT NULL,
 title TEXT NOT NULL,
 notes TEXT NOT NULL DEFAULT '',
 due_at TEXT NOT NULL,
 created_at TEXT NOT NULL,
 deleted_at TEXT,
 version INTEGER NOT NULL DEFAULT 1,
 UNIQUE(space_id,author_id,client_id)
);
CREATE INDEX idx_ddl_due ON ddl_tasks(space_id,due_at);
CREATE TABLE ddl_assignees (
 task_id TEXT NOT NULL REFERENCES ddl_tasks(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 completed_at TEXT,
 PRIMARY KEY(task_id,user_id)
);
CREATE INDEX idx_ddl_member ON ddl_assignees(user_id,task_id);

-- Shared chat/avatars/releases retain their own references. Only references
-- known to belong to the retired feature are released for normal media GC.
DELETE FROM media_refs WHERE entity_type IN ('food_option','post','gathering','poll','comment','draw_card','draw_attempt');
DELETE FROM sync_events WHERE entity_type IN ('food_option','post','gathering','poll','comment','draw_card','draw_attempt');
DELETE FROM idempotency_records WHERE operation LIKE 'food.%' OR operation LIKE '/food/%';
DROP TABLE meal_records;
DROP TABLE poll_votes;
DROP TABLE poll_options;
DROP TABLE polls;
DROP TABLE post_comments;
DROP TABLE post_likes;
DROP TABLE active_meal_slots;
DROP TABLE meal_participations;
DROP TABLE meal_gatherings;
DROP TABLE draw_attempts;
DROP TABLE draw_cards;
DROP TABLE post_media;
DROP TABLE food_posts;
DROP TABLE food_private_notes;
DROP TABLE food_favorites;
DROP TABLE food_option_media;
DROP TABLE food_options;
`})
}
