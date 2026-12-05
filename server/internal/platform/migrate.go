package platform

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
)

// migration is one ordered, verified schema step.
//
// Checksums are recorded so a changed migration is caught at startup rather
// than silently leaving databases in divergent shapes.
type migration struct {
	Version int
	Name    string
	SQL     string
}

var migrations = []migration{
	{
		Version: 1,
		Name:    "accounts_and_spaces",
		SQL: `
CREATE TABLE spaces (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    timezone     TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    member_limit INTEGER NOT NULL DEFAULT 4,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE users (
    id                  TEXT PRIMARY KEY,
    space_id            TEXT NOT NULL REFERENCES spaces(id),
    username_normalized TEXT NOT NULL,
    display_name        TEXT NOT NULL,
    password_hash       TEXT NOT NULL,
    role                TEXT NOT NULL CHECK (role IN ('OWNER','MEMBER')),
    status              TEXT NOT NULL CHECK (status IN ('ACTIVE','DISABLED')),
    password_changed_at TEXT,
    created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (space_id, username_normalized)
);

-- Only the digest is stored: a leaked database must not yield usable codes.
CREATE TABLE invites (
    id          TEXT PRIMARY KEY,
    space_id    TEXT NOT NULL REFERENCES spaces(id),
    code_hash   TEXT NOT NULL UNIQUE,
    created_by  TEXT NOT NULL REFERENCES users(id),
    expires_at  TEXT NOT NULL,
    consumed_by TEXT REFERENCES users(id),
    consumed_at TEXT,
    revoked_at  TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE sessions (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id),
    token_family_id TEXT NOT NULL,
    device_label    TEXT NOT NULL DEFAULT '',
    expires_at      TEXT NOT NULL,
    revoked_at      TEXT,
    last_seen_at    TEXT,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_sessions_family ON sessions(token_family_id);

-- Rotated rows are retained until expiry so reuse of an old token is
-- detectable rather than indistinguishable from a random invalid token.
CREATE TABLE refresh_tokens (
    id          TEXT PRIMARY KEY,
    session_id  TEXT NOT NULL REFERENCES sessions(id),
    token_hash  TEXT NOT NULL UNIQUE,
    expires_at  TEXT NOT NULL,
    used_at     TEXT,
    replaced_by TEXT,
    revoked_at  TEXT,
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_refresh_session ON refresh_tokens(session_id);

CREATE TABLE user_preferences (
    user_id              TEXT PRIMARY KEY REFERENCES users(id),
    theme                TEXT NOT NULL DEFAULT 'SYSTEM',
    notification_preview INTEGER NOT NULL DEFAULT 0,
    updated_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE audit_logs (
    id          TEXT PRIMARY KEY,
    space_id    TEXT NOT NULL REFERENCES spaces(id),
    actor_id    TEXT REFERENCES users(id),
    action      TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id   TEXT NOT NULL DEFAULT '',
    details     TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_audit_space_time ON audit_logs(space_id, created_at);
`,
	},
	{
		Version: 2,
		Name:    "schedule",
		SQL: `
CREATE TABLE terms (
    id           TEXT PRIMARY KEY,
    space_id     TEXT NOT NULL REFERENCES spaces(id),
    label        TEXT NOT NULL,
    start_monday TEXT NOT NULL,          -- YYYY-MM-DD, the Monday of teaching week 1
    week_count   INTEGER NOT NULL CHECK (week_count BETWEEN 1 AND 60),
    timezone     TEXT NOT NULL DEFAULT 'Asia/Shanghai',
    version      INTEGER NOT NULL DEFAULT 1,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (space_id, label)
);

-- Bell schedules are templates, not global constants: campuses differ, and a
-- term references the version it was imported with so later edits cannot
-- silently shift already-imported course times.
CREATE TABLE bell_schedules (
    id           TEXT PRIMARY KEY,
    space_id     TEXT NOT NULL REFERENCES spaces(id),
    label        TEXT NOT NULL,
    campus       TEXT NOT NULL DEFAULT '',
    periods_json TEXT NOT NULL,
    version      INTEGER NOT NULL DEFAULT 1,
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (space_id, label)
);

CREATE TABLE schedules (
    id                 TEXT PRIMARY KEY,
    space_id           TEXT NOT NULL REFERENCES spaces(id),
    owner_id           TEXT NOT NULL REFERENCES users(id),
    term_id            TEXT NOT NULL REFERENCES terms(id),
    bell_schedule_id   TEXT NOT NULL REFERENCES bell_schedules(id),
    bell_snapshot_json TEXT NOT NULL,
    current_revision   INTEGER NOT NULL DEFAULT 0,
    version            INTEGER NOT NULL DEFAULT 1,
    completeness       TEXT NOT NULL DEFAULT 'UNCONFIRMED'
                       CHECK (completeness IN ('COMPLETE','PARTIAL','UNCONFIRMED')),
    source_type        TEXT NOT NULL DEFAULT '',
    imported_at        TEXT,
    updated_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (owner_id, term_id)
);

CREATE TABLE schedule_revisions (
    id                 TEXT PRIMARY KEY,
    schedule_id        TEXT NOT NULL REFERENCES schedules(id),
    revision_no        INTEGER NOT NULL,
    snapshot_json      TEXT NOT NULL,
    adapter_version    TEXT NOT NULL DEFAULT '',
    source_digest      TEXT NOT NULL DEFAULT '',
    created_at         TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (schedule_id, revision_no)
);

CREATE TABLE courses (
    id               TEXT PRIMARY KEY,
    schedule_id      TEXT NOT NULL REFERENCES schedules(id),
    logical_key      TEXT NOT NULL,
    course_code      TEXT NOT NULL DEFAULT '',
    section_code     TEXT NOT NULL DEFAULT '',
    title            TEXT NOT NULL,
    teacher          TEXT NOT NULL DEFAULT '',
    campus           TEXT NOT NULL DEFAULT '',
    note             TEXT NOT NULL DEFAULT '',
    source_course_id INTEGER NOT NULL DEFAULT 0,
    UNIQUE (schedule_id, logical_key)
);
CREATE INDEX idx_courses_schedule ON courses(schedule_id);

-- One row per timing slot. Weeks are per meeting, never merged across a
-- course: the same course is published for the same weekday/period with
-- different week sets (verified on the live page).
CREATE TABLE course_meetings (
    id                 TEXT PRIMARY KEY,
    course_id          TEXT NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
    source_meeting_key TEXT NOT NULL DEFAULT '',
    weekday            INTEGER NOT NULL CHECK (weekday BETWEEN 1 AND 7),
    start_period       INTEGER NOT NULL CHECK (start_period > 0),
    end_period         INTEGER NOT NULL CHECK (end_period >= start_period),
    start_minute       INTEGER NOT NULL CHECK (start_minute BETWEEN 0 AND 1440),
    end_minute         INTEGER NOT NULL CHECK (end_minute BETWEEN 0 AND 1440),
    weeks_json         TEXT NOT NULL,
    location           TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_meetings_course ON course_meetings(course_id);

CREATE TABLE course_exceptions (
    id                TEXT PRIMARY KEY,
    course_id         TEXT NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
    meeting_id        TEXT REFERENCES course_meetings(id) ON DELETE CASCADE,
    date              TEXT NOT NULL,
    action            TEXT NOT NULL CHECK (action IN ('CANCEL','REPLACE','ADD')),
    override_start    INTEGER,
    override_end      INTEGER,
    override_location TEXT,
    reason            TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_exceptions_course_date ON course_exceptions(course_id, date);

CREATE TABLE busy_blocks (
    id           TEXT PRIMARY KEY,
    space_id     TEXT NOT NULL REFERENCES spaces(id),
    owner_id     TEXT NOT NULL REFERENCES users(id),
    local_date   TEXT NOT NULL,
    start_minute INTEGER NOT NULL CHECK (start_minute BETWEEN 0 AND 1440),
    end_minute   INTEGER NOT NULL CHECK (end_minute BETWEEN 0 AND 1440),
    visibility   TEXT NOT NULL CHECK (visibility IN ('SHARED_TITLE','BUSY_ONLY')),
    title        TEXT NOT NULL DEFAULT '',
    CHECK (end_minute > start_minute)
);
CREATE INDEX idx_busy_owner_date ON busy_blocks(owner_id, local_date);

CREATE TABLE course_match_groups (
    id           TEXT PRIMARY KEY,
    space_id     TEXT NOT NULL REFERENCES spaces(id),
    term_id      TEXT NOT NULL REFERENCES terms(id),
    created_at   TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE course_match_members (
    group_id            TEXT NOT NULL REFERENCES course_match_groups(id) ON DELETE CASCADE,
    course_id           TEXT NOT NULL REFERENCES courses(id) ON DELETE CASCADE,
    confirmation_source TEXT NOT NULL,
    PRIMARY KEY (group_id, course_id)
);
`,
	},
}

// Migrate applies pending migrations, each in its own transaction, and
// verifies that previously applied migrations still match their recorded
// checksums.
//
// The checksum check is what makes editing a shipped migration a loud startup
// failure instead of a silent divergence between a fresh database and an
// existing one: once a migration has been applied anywhere, its text must not
// change again.
func Migrate(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version    INTEGER PRIMARY KEY,
    name       TEXT NOT NULL,
    checksum   TEXT NOT NULL DEFAULT '',
    applied_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}
	// Older databases predate the checksum column; add it rather than refusing
	// to start, so an existing deployment can still be upgraded.
	if err := ensureChecksumColumn(ctx, db); err != nil {
		return err
	}

	applied := map[int]appliedMigration{}
	rows, err := db.QueryContext(ctx,
		`SELECT version, name, checksum FROM schema_migrations`)
	if err != nil {
		return fmt.Errorf("read schema version: %w", err)
	}
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var a appliedMigration
			if err := rows.Scan(&a.Version, &a.Name, &a.Checksum); err != nil {
				return err
			}
			applied[a.Version] = a
		}
		return rows.Err()
	}()
	if err != nil {
		return err
	}

	// Refuse to start if an applied migration's text has changed.
	for _, m := range migrations {
		a, ok := applied[m.Version]
		if !ok {
			continue
		}
		if a.Name != m.Name {
			return fmt.Errorf(
				"迁移 %d 名称不一致：数据库记录为 %q，代码中为 %q；"+
					"已发布的迁移不得重命名，请新增一个迁移",
				m.Version, a.Name, m.Name)
		}
		if a.Checksum != "" && a.Checksum != migrationChecksum(m) {
			return fmt.Errorf(
				"迁移 %d (%s) 的内容已被修改，但该迁移已在数据库中应用；"+
					"已发布的迁移不得修改，请新增一个迁移来做变更",
				m.Version, m.Name)
		}
	}

	for _, m := range migrations {
		if _, ok := applied[m.Version]; ok {
			continue
		}
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, m.SQL); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %d (%s): %w", m.Version, m.Name, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schema_migrations (version, name, checksum) VALUES (?,?,?)`,
			m.Version, m.Name, migrationChecksum(m)); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// appliedMigration is one row of schema_migrations.
type appliedMigration struct {
	Version  int
	Name     string
	Checksum string
}

// migrationChecksum digests the version, name and body of a migration.
func migrationChecksum(m migration) string {
	h := sha256.New()
	fmt.Fprintf(h, "%d\x00%s\x00%s", m.Version, m.Name, m.SQL)
	return hex.EncodeToString(h.Sum(nil))
}

// ensureChecksumColumn adds the checksum column to pre-existing databases.
func ensureChecksumColumn(ctx context.Context, db *sql.DB) error {
	rows, err := db.QueryContext(ctx, `PRAGMA table_info(schema_migrations)`)
	if err != nil {
		return err
	}
	var hasChecksum bool
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var (
				cid        int
				name, ctyp string
				notnull    int
				dflt       sql.NullString
				pk         int
			)
			if err := rows.Scan(&cid, &name, &ctyp, &notnull, &dflt, &pk); err != nil {
				return err
			}
			if name == "checksum" {
				hasChecksum = true
			}
		}
		return rows.Err()
	}()
	if err != nil {
		return err
	}
	if hasChecksum {
		return nil
	}
	_, err = db.ExecContext(ctx,
		`ALTER TABLE schema_migrations ADD COLUMN checksum TEXT NOT NULL DEFAULT ''`)
	return err
}
