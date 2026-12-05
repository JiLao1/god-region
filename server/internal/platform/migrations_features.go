package platform

// Migrations for the shared infrastructure (media, sync, idempotency) plus the
// food and chat features.
//
// These are appended to the slice declared in migrate.go rather than editing
// existing entries: an applied migration must never change, because its
// checksum is recorded and verified at startup.

func init() {
	migrations = append(migrations, foodChatMigrations...)
}

var foodChatMigrations = []migration{
	{
		Version: 3,
		Name:    "media_sync_idempotency",
		SQL: `
-- Uploaded bytes live on disk under an immutable key; this table records what
-- exists and who may read it.
CREATE TABLE media_objects (
    id            TEXT PRIMARY KEY,
    space_id      TEXT NOT NULL REFERENCES spaces(id),
    uploaded_by   TEXT NOT NULL REFERENCES users(id),
    storage_key   TEXT NOT NULL UNIQUE,
    original_name TEXT NOT NULL DEFAULT '',
    mime          TEXT NOT NULL DEFAULT '',
    size_bytes    INTEGER NOT NULL DEFAULT 0,
    sha256        TEXT NOT NULL DEFAULT '',
    purpose       TEXT NOT NULL DEFAULT '',
    state         TEXT NOT NULL CHECK (state IN ('UPLOADING','READY','DELETING','DELETED')),
    width         INTEGER,
    height        INTEGER,
    duration_ms   INTEGER,
    created_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    completed_at  TEXT
);
CREATE INDEX idx_media_state ON media_objects(state);
CREATE INDEX idx_media_space ON media_objects(space_id, created_at);

-- Which business objects reference a medium. Deletion checks this table, so a
-- picture still used by an old draw card cannot be collected.
CREATE TABLE media_refs (
    media_id    TEXT NOT NULL REFERENCES media_objects(id) ON DELETE CASCADE,
    entity_type TEXT NOT NULL,
    entity_id   TEXT NOT NULL,
    ref_role    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (media_id, entity_type, entity_id, ref_role)
);
CREATE INDEX idx_media_refs_entity ON media_refs(entity_type, entity_id);

-- Append-only change log. Written in the same transaction as the change it
-- describes, so a crash between commit and broadcast cannot lose an event.
CREATE TABLE sync_events (
    event_id       INTEGER PRIMARY KEY AUTOINCREMENT,
    space_id       TEXT NOT NULL REFERENCES spaces(id),
    entity_type    TEXT NOT NULL,
    entity_id      TEXT NOT NULL,
    entity_version INTEGER NOT NULL DEFAULT 0,
    event_type     TEXT NOT NULL,
    audience       TEXT NOT NULL DEFAULT 'SPACE' CHECK (audience IN ('SPACE','USER','OWNER')),
    -- Set when audience is USER, so private events can be filtered per reader.
    audience_user  TEXT REFERENCES users(id),
    payload_json   TEXT NOT NULL DEFAULT '{}',
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_sync_space_event ON sync_events(space_id, event_id);
CREATE INDEX idx_sync_audience ON sync_events(space_id, audience, audience_user);

-- Replay protection: a retried request returns the recorded response instead of
-- performing the action twice.
CREATE TABLE idempotency_records (
    actor_id        TEXT NOT NULL REFERENCES users(id),
    operation       TEXT NOT NULL,
    key             TEXT NOT NULL,
    request_hash    TEXT NOT NULL DEFAULT '',
    response_status INTEGER NOT NULL DEFAULT 0,
    response_json   TEXT NOT NULL DEFAULT '{}',
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    expires_at      TEXT NOT NULL,
    PRIMARY KEY (actor_id, operation, key)
);
CREATE INDEX idx_idem_expiry ON idempotency_records(expires_at);

CREATE TABLE app_releases (
    id                  TEXT PRIMARY KEY,
    version_code        INTEGER NOT NULL UNIQUE,
    version_name        TEXT NOT NULL,
    min_sdk             INTEGER NOT NULL DEFAULT 26,
    min_supported_code  INTEGER NOT NULL DEFAULT 1,
    apk_media_id        TEXT REFERENCES media_objects(id),
    sha256              TEXT NOT NULL DEFAULT '',
    signing_cert_sha256 TEXT NOT NULL DEFAULT '',
    notes               TEXT NOT NULL DEFAULT '',
    published_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    status              TEXT NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PUBLISHED','WITHDRAWN'))
);

CREATE TABLE backup_runs (
    id               TEXT PRIMARY KEY,
    started_at       TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    completed_at     TEXT,
    status           TEXT NOT NULL DEFAULT 'RUNNING' CHECK (status IN ('RUNNING','OK','FAILED')),
    manifest_path    TEXT NOT NULL DEFAULT '',
    database_version INTEGER NOT NULL DEFAULT 0,
    error_summary    TEXT NOT NULL DEFAULT ''
);
`,
	},
	{
		Version: 4,
		Name:    "food",
		SQL: `
CREATE TABLE food_options (
    id             TEXT PRIMARY KEY,
    space_id       TEXT NOT NULL REFERENCES spaces(id),
    owner_id       TEXT NOT NULL REFERENCES users(id),
    kind           TEXT NOT NULL CHECK (kind IN ('DISH','SHOP')),
    name           TEXT NOT NULL,
    -- A dish may belong to a shop; the shop itself cannot point at another shop.
    shop_option_id TEXT REFERENCES food_options(id),
    area           TEXT NOT NULL DEFAULT '',
    address_text   TEXT NOT NULL DEFAULT '',
    min_price_fen  INTEGER,
    max_price_fen  INTEGER,
    meal_types_json TEXT NOT NULL DEFAULT '[]',
    tags_json      TEXT NOT NULL DEFAULT '[]',
    ingredient_note TEXT NOT NULL DEFAULT '',
    shared_note    TEXT NOT NULL DEFAULT '',
    enabled        INTEGER NOT NULL DEFAULT 1,
    archived_at    TEXT,
    version        INTEGER NOT NULL DEFAULT 1,
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    -- Prices are unknown or ordered; an unknown price is NULL, never 0.
    CHECK (min_price_fen IS NULL OR min_price_fen >= 0),
    CHECK (max_price_fen IS NULL OR max_price_fen >= 0),
    CHECK (min_price_fen IS NULL OR max_price_fen IS NULL OR max_price_fen >= min_price_fen)
);
CREATE INDEX idx_food_options_space ON food_options(space_id, enabled, archived_at);

CREATE TABLE food_option_media (
    option_id TEXT NOT NULL REFERENCES food_options(id) ON DELETE CASCADE,
    media_id  TEXT NOT NULL REFERENCES media_objects(id),
    position  INTEGER NOT NULL CHECK (position BETWEEN 0 AND 3),
    PRIMARY KEY (option_id, position)
);

-- Favourites and private notes are per-user and never broadcast to the space.
CREATE TABLE food_favorites (
    user_id   TEXT NOT NULL REFERENCES users(id),
    option_id TEXT NOT NULL REFERENCES food_options(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (user_id, option_id)
);

CREATE TABLE food_private_notes (
    user_id   TEXT NOT NULL REFERENCES users(id),
    option_id TEXT NOT NULL REFERENCES food_options(id) ON DELETE CASCADE,
    note      TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (user_id, option_id)
);

-- One table carries all four post kinds so likes and comments need only one
-- implementation instead of four parallel ones.
CREATE TABLE food_posts (
    id         TEXT PRIMARY KEY,
    space_id   TEXT NOT NULL REFERENCES spaces(id),
    author_id  TEXT NOT NULL REFERENCES users(id),
    type       TEXT NOT NULL CHECK (type IN ('SHARE','DRAW','MEETUP','POLL')),
    text       TEXT NOT NULL DEFAULT '',
    local_date TEXT NOT NULL,
    meal_type  TEXT CHECK (meal_type IS NULL OR meal_type IN ('BREAKFAST','LUNCH','DINNER','LATE_NIGHT')),
    version    INTEGER NOT NULL DEFAULT 1,
    deleted_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_posts_space_time ON food_posts(space_id, created_at DESC, id);
CREATE INDEX idx_posts_date_meal ON food_posts(space_id, local_date, meal_type);

CREATE TABLE post_media (
    post_id  TEXT NOT NULL REFERENCES food_posts(id) ON DELETE CASCADE,
    media_id TEXT NOT NULL REFERENCES media_objects(id),
    position INTEGER NOT NULL CHECK (position BETWEEN 0 AND 3),
    PRIMARY KEY (post_id, position)
);

-- One durable card per person per meal. Redrawing updates this card rather than
-- creating another, so a repeated request cannot produce duplicate cards.
CREATE TABLE draw_cards (
    id                  TEXT PRIMARY KEY,
    space_id            TEXT NOT NULL REFERENCES spaces(id),
    post_id             TEXT NOT NULL UNIQUE REFERENCES food_posts(id) ON DELETE CASCADE,
    owner_id            TEXT NOT NULL REFERENCES users(id),
    local_date          TEXT NOT NULL,
    meal_type           TEXT NOT NULL CHECK (meal_type IN ('BREAKFAST','LUNCH','DINNER','LATE_NIGHT')),
    current_attempt_id  TEXT,
    current_gathering_id TEXT,
    version             INTEGER NOT NULL DEFAULT 1,
    created_at          TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (owner_id, local_date, meal_type)
);

-- Attempt history. The result snapshot is immutable, so a later rename or
-- archival of the option does not rewrite what was actually drawn.
CREATE TABLE draw_attempts (
    id                   TEXT PRIMARY KEY,
    card_id              TEXT NOT NULL REFERENCES draw_cards(id) ON DELETE CASCADE,
    attempt_no           INTEGER NOT NULL,
    result_option_id     TEXT REFERENCES food_options(id),
    result_snapshot_json TEXT NOT NULL,
    filter_snapshot_json TEXT NOT NULL DEFAULT '{}',
    pool_count           INTEGER NOT NULL DEFAULT 0,
    created_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (card_id, attempt_no)
);

CREATE TABLE meal_gatherings (
    id                   TEXT PRIMARY KEY,
    post_id              TEXT NOT NULL REFERENCES food_posts(id) ON DELETE CASCADE,
    generation           INTEGER NOT NULL DEFAULT 1,
    space_id             TEXT NOT NULL REFERENCES spaces(id),
    host_id              TEXT NOT NULL REFERENCES users(id),
    local_date           TEXT NOT NULL,
    meal_type            TEXT NOT NULL CHECK (meal_type IN ('BREAKFAST','LUNCH','DINNER','LATE_NIGHT')),
    scheduled_at         TEXT,
    meetup_place         TEXT NOT NULL DEFAULT '',
    option_snapshot_json TEXT NOT NULL DEFAULT '{}',
    state                TEXT NOT NULL CHECK (state IN ('OPEN','LOCKED','COMPLETED','CANCELLED')),
    closes_at            TEXT NOT NULL,
    version              INTEGER NOT NULL DEFAULT 1,
    created_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    UNIQUE (post_id, generation)
);
CREATE INDEX idx_gatherings_date ON meal_gatherings(space_id, local_date, meal_type);

-- At most one live gathering per post: a redraw cancels the old one first.
CREATE UNIQUE INDEX idx_gathering_one_live ON meal_gatherings(post_id)
    WHERE state IN ('OPEN','LOCKED');

CREATE TABLE meal_participations (
    id           TEXT PRIMARY KEY,
    gathering_id TEXT NOT NULL REFERENCES meal_gatherings(id) ON DELETE CASCADE,
    user_id      TEXT NOT NULL REFERENCES users(id),
    joined_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    left_at      TEXT,
    final_status TEXT NOT NULL DEFAULT 'JOINED' CHECK (final_status IN ('JOINED','LEFT','CANCELLED'))
);
CREATE INDEX idx_participation_gathering ON meal_participations(gathering_id, user_id);
CREATE INDEX idx_participation_user ON meal_participations(user_id);

-- The single-active-commitment rule is enforced by the primary key: a person
-- cannot hold two live meal slots for the same date and meal.
CREATE TABLE active_meal_slots (
    space_id        TEXT NOT NULL REFERENCES spaces(id),
    user_id         TEXT NOT NULL REFERENCES users(id),
    local_date      TEXT NOT NULL,
    meal_type       TEXT NOT NULL,
    participation_id TEXT NOT NULL REFERENCES meal_participations(id) ON DELETE CASCADE,
    gathering_id    TEXT NOT NULL REFERENCES meal_gatherings(id) ON DELETE CASCADE,
    PRIMARY KEY (space_id, user_id, local_date, meal_type)
);

CREATE TABLE post_likes (
    post_id    TEXT NOT NULL REFERENCES food_posts(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (post_id, user_id)
);

CREATE TABLE post_comments (
    id                TEXT PRIMARY KEY,
    post_id           TEXT NOT NULL REFERENCES food_posts(id) ON DELETE CASCADE,
    author_id         TEXT NOT NULL REFERENCES users(id),
    -- One level of replies only; a root comment has no parent.
    parent_id         TEXT REFERENCES post_comments(id) ON DELETE CASCADE,
    reply_to_user_id  TEXT REFERENCES users(id),
    text              TEXT NOT NULL DEFAULT '',
    deleted_at        TEXT,
    version           INTEGER NOT NULL DEFAULT 1,
    created_at        TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_comments_post ON post_comments(post_id, created_at);

CREATE TABLE polls (
    id              TEXT PRIMARY KEY,
    post_id         TEXT NOT NULL UNIQUE REFERENCES food_posts(id) ON DELETE CASCADE,
    author_id       TEXT NOT NULL REFERENCES users(id),
    question        TEXT NOT NULL,
    multiple_choice INTEGER NOT NULL DEFAULT 0,
    closes_at       TEXT NOT NULL,
    state           TEXT NOT NULL DEFAULT 'OPEN' CHECK (state IN ('OPEN','CLOSED','CANCELLED')),
    version         INTEGER NOT NULL DEFAULT 1,
    created_at      TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE poll_options (
    id             TEXT PRIMARY KEY,
    poll_id        TEXT NOT NULL REFERENCES polls(id) ON DELETE CASCADE,
    position       INTEGER NOT NULL CHECK (position BETWEEN 0 AND 7),
    text           TEXT NOT NULL,
    food_option_id TEXT REFERENCES food_options(id),
    snapshot_json  TEXT NOT NULL DEFAULT '{}',
    UNIQUE (poll_id, position)
);

CREATE TABLE poll_votes (
    poll_id    TEXT NOT NULL REFERENCES polls(id) ON DELETE CASCADE,
    option_id  TEXT NOT NULL REFERENCES poll_options(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (poll_id, option_id, user_id)
);

-- "I ate this" is a deliberate act by the person, never inferred from having
-- joined or drawn something.
CREATE TABLE meal_records (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id),
    gathering_id TEXT REFERENCES meal_gatherings(id),
    post_id      TEXT REFERENCES food_posts(id),
    local_date   TEXT NOT NULL,
    meal_type    TEXT NOT NULL,
    confirmed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);
CREATE INDEX idx_meal_records_user ON meal_records(user_id, local_date);
`,
	},
	{
		Version: 5,
		Name:    "chat",
		SQL: `
-- Exactly one room per space; the unique constraint makes "a second group"
-- unrepresentable rather than merely discouraged.
CREATE TABLE chat_rooms (
    id         TEXT PRIMARY KEY,
    space_id   TEXT NOT NULL UNIQUE REFERENCES spaces(id),
    name       TEXT NOT NULL DEFAULT '宿舍群聊',
    next_seq   INTEGER NOT NULL DEFAULT 1,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
);

CREATE TABLE chat_messages (
    id                TEXT PRIMARY KEY,
    room_id           TEXT NOT NULL REFERENCES chat_rooms(id) ON DELETE CASCADE,
    seq               INTEGER NOT NULL,
    author_id         TEXT NOT NULL REFERENCES users(id),
    client_message_id TEXT NOT NULL,
    kind              TEXT NOT NULL CHECK (kind IN ('TEXT','IMAGE','FILE','VOICE','SYSTEM')),
    text              TEXT NOT NULL DEFAULT '',
    sent_at           TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    recalled_at       TEXT,
    removed_by        TEXT REFERENCES users(id),
    version           INTEGER NOT NULL DEFAULT 1,
    -- seq ordering is per room; the client id makes a resend idempotent.
    UNIQUE (room_id, seq),
    UNIQUE (author_id, client_message_id)
);
CREATE INDEX idx_messages_room_seq ON chat_messages(room_id, seq DESC);

CREATE TABLE message_media (
    message_id TEXT NOT NULL REFERENCES chat_messages(id) ON DELETE CASCADE,
    media_id   TEXT NOT NULL REFERENCES media_objects(id),
    position   INTEGER NOT NULL CHECK (position BETWEEN 0 AND 3),
    PRIMARY KEY (message_id, position)
);

-- The read cursor only ever advances, so a client that loads an older page
-- cannot mark newer messages unread.
CREATE TABLE chat_read_states (
    room_id       TEXT NOT NULL REFERENCES chat_rooms(id) ON DELETE CASCADE,
    user_id       TEXT NOT NULL REFERENCES users(id),
    last_read_seq INTEGER NOT NULL DEFAULT 0,
    updated_at    TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now')),
    PRIMARY KEY (room_id, user_id)
);
`,
	},
}

// Migration 6 adds the APK size to a release.
//
// It is a separate migration rather than an edit to migration 3 because that one
// has already been applied: changing a shipped migration is refused at startup,
// which is the whole point of the checksum guard.
func init() {
	migrations = append(migrations, migration{
		Version: 6,
		Name:    "release_size",
		SQL: `
ALTER TABLE app_releases ADD COLUMN size_bytes INTEGER NOT NULL DEFAULT 0;
`,
	})
}

// Migration 7 adds the member avatar.
//
// Nullable rather than defaulted to a placeholder id: "no avatar" has no row to
// point at, and a NULL is what makes the client fall back to drawing an initial.
func init() {
	migrations = append(migrations, migration{
		Version: 7,
		Name:    "user_avatar",
		SQL: `
ALTER TABLE users ADD COLUMN avatar_media_id TEXT;
`,
	})
}
