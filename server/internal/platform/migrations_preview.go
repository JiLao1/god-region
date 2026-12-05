package platform

func init() {
	migrations = append(migrations, migration{Version: 9, Name: "targeted_preview_releases", SQL: `
ALTER TABLE app_releases ADD COLUMN channel TEXT NOT NULL DEFAULT 'STABLE' CHECK(channel IN ('STABLE','PREVIEW'));
CREATE TABLE release_recipients (
 release_id TEXT NOT NULL REFERENCES app_releases(id) ON DELETE CASCADE,
 user_id TEXT NOT NULL REFERENCES users(id),
 PRIMARY KEY(release_id,user_id)
);
CREATE INDEX idx_release_recipient ON release_recipients(user_id,release_id);
`})
}
