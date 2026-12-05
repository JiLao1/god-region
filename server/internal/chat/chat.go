// Package chat implements the single shared conversation: one room per space,
// strictly ordered messages, recall, and per-user read cursors.
package chat

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	synclog "github.com/godregion/server/internal/sync"
)

const iso = "2006-01-02T15:04:05.000Z"

// Limits from the interface contract.
const (
	MaxTextRunes       = 4000
	MaxImagesPerMessage = 4
	// RecallWindow is how long an author may retract their own message.
	RecallWindow = 120 * time.Second
	// DefaultPageSize and MaxPageSize bound history requests.
	DefaultPageSize = 50
	MaxPageSize     = 100
)

// Message kinds.
const (
	KindText   = "TEXT"
	KindImage  = "IMAGE"
	KindFile   = "FILE"
	KindVoice  = "VOICE"
	KindSystem = "SYSTEM"
)

var (
	ErrNotFound      = errors.New("消息不存在")
	ErrRecallExpired = errors.New("超过撤回时限，无法撤回")
	ErrNotAuthor     = errors.New("只有作者可以撤回")
	ErrNotAllowed    = errors.New("没有执行该操作的权限")
	ErrBadKind       = errors.New("消息类型无效")
	ErrEmptyMessage  = errors.New("消息内容不能为空")
	ErrTooLong       = errors.New("消息内容过长")
	ErrRoomMissing   = errors.New("群聊尚未创建")
)

// Message is one entry in the conversation.
type Message struct {
	ID              string   `json:"id"`
	Seq             int64    `json:"seq"`
	AuthorID        string   `json:"author_id"`
	AuthorName      string   `json:"author_name,omitempty"`
	ClientMessageID string   `json:"client_message_id"`
	Kind            string   `json:"kind"`
	Text            string   `json:"text"`
	MediaIDs        []string `json:"media_ids"`
	SentAt          string   `json:"sent_at"`
	RecalledAt      string   `json:"recalled_at,omitempty"`
	Recalled        bool     `json:"recalled"`
	// RemovedBy is set when an owner administratively removed the message, so
	// the UI can distinguish that from an author's own recall.
	RemovedBy   string `json:"removed_by,omitempty"`
	RemovedByName string `json:"removed_by_name,omitempty"`
	Version     int    `json:"version"`
}

// Room is the space's single conversation.
type Room struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	LatestSeq     int64            `json:"latest_seq"`
	MemberIDs     []string         `json:"member_ids"`
	ReadStates    map[string]int64 `json:"read_states"`
	UnreadCount   int64            `json:"unread_count"`
}

// Store persists chat data.
type Store struct {
	db  *sql.DB
	now func() time.Time
}

// NewStore builds a chat store.
func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

// EnsureRoom creates the space's room if it does not exist.
//
// The unique constraint on space_id makes a second room impossible, so this is
// safe to call repeatedly from any code path that needs the room.
func (s *Store) EnsureRoom(ctx context.Context, spaceID, name string) (*Room, error) {
	if strings.TrimSpace(name) == "" {
		name = "宿舍群聊"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM chat_rooms WHERE space_id = ?`, spaceID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		id = uuid.NewString()
		if _, err := tx.ExecContext(ctx, `
INSERT INTO chat_rooms (id, space_id, name, next_seq, created_at) VALUES (?,?,?,1,?)`,
			id, spaceID, name, s.now().UTC().Format(iso)); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.LoadRoom(ctx, spaceID, "")
}

// LoadRoom reads the room with members and read cursors.
func (s *Store) LoadRoom(ctx context.Context, spaceID, viewerID string) (*Room, error) {
	var r Room
	err := s.db.QueryRowContext(ctx, `
SELECT id, name, next_seq - 1 FROM chat_rooms WHERE space_id = ?`, spaceID).Scan(&r.ID, &r.Name, &r.LatestSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRoomMissing
	}
	if err != nil {
		return nil, err
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT id FROM users WHERE space_id = ? AND status = 'ACTIVE' ORDER BY created_at`, spaceID)
	if err != nil {
		return nil, err
	}
	r.MemberIDs = []string{}
	err = func() error {
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			r.MemberIDs = append(r.MemberIDs, id)
		}
		return rows.Err()
	}()
	if err != nil {
		return nil, err
	}

	r.ReadStates = map[string]int64{}
	srows, err := s.db.QueryContext(ctx,
		`SELECT user_id, last_read_seq FROM chat_read_states WHERE room_id = ?`, r.ID)
	if err != nil {
		return nil, err
	}
	err = func() error {
		defer srows.Close()
		for srows.Next() {
			var uid string
			var seq int64
			if err := srows.Scan(&uid, &seq); err != nil {
				return err
			}
			r.ReadStates[uid] = seq
		}
		return srows.Err()
	}()
	if err != nil {
		return nil, err
	}
	if viewerID != "" {
		r.UnreadCount = r.LatestSeq - r.ReadStates[viewerID]
		if r.UnreadCount < 0 {
			r.UnreadCount = 0
		}
	}
	return &r, nil
}

// SendInput describes an outgoing message.
type SendInput struct {
	ClientMessageID string
	Kind            string
	Text            string
	MediaIDs        []string
}

// RequestHash digests a request body so a reused client id with different
// content can be detected rather than silently answered with the old message.
func (in SendInput) RequestHash() string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s", in.Kind, in.Text, strings.Join(in.MediaIDs, ","))
	return hex.EncodeToString(h.Sum(nil))
}

// SendSystem stores a server-authored notice.
//
// It exists as a separate entry point so that "the server may post notices" is
// an explicit, greppable capability rather than a flag smuggled through the
// client-facing validator.
func (s *Store) SendSystem(ctx context.Context, spaceID, actorID, text string) (*Message, error) {
	if strings.TrimSpace(text) == "" {
		return nil, ErrEmptyMessage
	}
	in := SendInput{
		ClientMessageID: "sys-" + uuid.NewString(),
		Kind:            KindSystem,
		Text:            text,
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var roomID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM chat_rooms WHERE space_id = ?`, spaceID).Scan(&roomID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrRoomMissing
	}
	if err != nil {
		return nil, err
	}
	seq, err := allocateSeq(ctx, tx, roomID)
	if err != nil {
		return nil, err
	}
	id := uuid.NewString()
	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO chat_messages (id, room_id, seq, author_id, client_message_id, kind, text, sent_at, version)
VALUES (?,?,?,?,?,?,?,?,1)`,
		id, roomID, seq, actorID, in.ClientMessageID, KindSystem, text, now); err != nil {
		return nil, err
	}
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityMessage, id, 1,
		synclog.ActionCreated, synclog.AudienceSpace, "", map[string]any{"seq": seq}); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetMessageByID(ctx, spaceID, id)
}

// Send stores a message and allocates its sequence number.
//
// Allocation and insertion happen in one immediate transaction, so two
// concurrent sends cannot receive the same seq and the room's counter can never
// disagree with the messages that exist.
func (s *Store) Send(ctx context.Context, spaceID, authorID string, in SendInput) (*Message, bool, error) {
	if err := validateInput(&in); err != nil {
		return nil, false, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var roomID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM chat_rooms WHERE space_id = ?`, spaceID).Scan(&roomID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, ErrRoomMissing
	}
	if err != nil {
		return nil, false, err
	}

	// A retried send returns the original message instead of posting again.
	var existingID string
	var existingSeq int64
	err = tx.QueryRowContext(ctx, `
SELECT id, seq FROM chat_messages WHERE author_id = ? AND client_message_id = ?`,
		authorID, in.ClientMessageID).Scan(&existingID, &existingSeq)
	if err == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		msg, err := s.GetMessageByID(ctx, spaceID, existingID)
		return msg, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, false, err
	}

	// Validate attachments while the transaction is open but before writing.
	for _, mid := range in.MediaIDs {
		var (
			state, space, uploader string
		)
		err := tx.QueryRowContext(ctx, `
SELECT state, space_id, uploaded_by FROM media_objects WHERE id = ?`, mid).Scan(&state, &space, &uploader)
		if errors.Is(err, sql.ErrNoRows) || space != spaceID {
			return nil, false, fmt.Errorf("附件不存在或不属于本空间")
		}
		if err != nil {
			return nil, false, err
		}
		if state != "READY" {
			return nil, false, fmt.Errorf("附件尚未上传完成")
		}
	}

	seq, err := allocateSeq(ctx, tx, roomID)
	if err != nil {
		return nil, false, err
	}

	id := uuid.NewString()
	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO chat_messages (id, room_id, seq, author_id, client_message_id, kind, text, sent_at, version)
VALUES (?,?,?,?,?,?,?,?,1)`,
		id, roomID, seq, authorID, in.ClientMessageID, in.Kind, in.Text, now); err != nil {
		return nil, false, err
	}
	for i, mid := range in.MediaIDs {
		if i >= MaxImagesPerMessage {
			break
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO message_media (message_id, media_id, position) VALUES (?,?,?)`, id, mid, i); err != nil {
			return nil, false, err
		}
		// Referencing the medium keeps it alive for garbage collection.
		if _, err := tx.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)
ON CONFLICT DO NOTHING`, mid, "message", id, "attachment"); err != nil {
			return nil, false, err
		}
	}

	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityMessage, id, 1,
		synclog.ActionCreated, synclog.AudienceSpace, "", map[string]any{"seq": seq}); err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}

	msg, err := s.GetMessageByID(ctx, spaceID, id)
	return msg, true, err
}

// allocateSeq reserves the next sequence number for a room.
func allocateSeq(ctx context.Context, tx *sql.Tx, roomID string) (int64, error) {
	var seq int64
	if err := tx.QueryRowContext(ctx,
		`SELECT next_seq FROM chat_rooms WHERE id = ?`, roomID).Scan(&seq); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chat_rooms SET next_seq = next_seq + 1 WHERE id = ?`, roomID); err != nil {
		return 0, err
	}
	return seq, nil
}

func validateInput(in *SendInput) error {
	in.Text = strings.TrimSpace(in.Text)
	switch in.Kind {
	case KindText:
		if in.Text == "" {
			return ErrEmptyMessage
		}
		if len([]rune(in.Text)) > MaxTextRunes {
			return ErrTooLong
		}
		if len(in.MediaIDs) > 0 {
			return fmt.Errorf("文字消息不应携带附件")
		}
	case KindImage:
		if len(in.MediaIDs) == 0 {
			return fmt.Errorf("图片消息需要至少一张图片")
		}
		if len(in.MediaIDs) > MaxImagesPerMessage {
			return fmt.Errorf("每条消息最多 4 张图片")
		}
	case KindFile, KindVoice:
		if len(in.MediaIDs) != 1 {
			return fmt.Errorf("该类型消息需要且仅需要一个附件")
		}
	case KindSystem:
		// System messages are produced by the server, never by a client.
		return fmt.Errorf("不能发送系统消息")
	default:
		return ErrBadKind
	}
	if in.ClientMessageID == "" {
		return fmt.Errorf("缺少 client_message_id")
	}
	if len(in.ClientMessageID) > 64 {
		return fmt.Errorf("client_message_id 过长")
	}
	return nil
}

// GetMessageByID loads one message.
func (s *Store) GetMessageByID(ctx context.Context, spaceID, id string) (*Message, error) {
	row := s.db.QueryRowContext(ctx, `
SELECT m.id, m.seq, m.author_id, COALESCE(u.display_name,''), m.client_message_id, m.kind, m.text,
       m.sent_at, m.recalled_at, m.removed_by, m.version
FROM chat_messages m
LEFT JOIN users u ON u.id = m.author_id
JOIN chat_rooms r ON r.id = m.room_id
WHERE m.id = ? AND r.space_id = ?`, id, spaceID)
	return scanMessage(row, s)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMessage(row rowScanner, s *Store) (*Message, error) {
	var (
		m          Message
		recalledAt sql.NullString
		removedBy  sql.NullString
	)
	if err := row.Scan(&m.ID, &m.Seq, &m.AuthorID, &m.AuthorName, &m.ClientMessageID, &m.Kind,
		&m.Text, &m.SentAt, &recalledAt, &removedBy, &m.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if recalledAt.Valid {
		m.RecalledAt = recalledAt.String
		m.Recalled = true
	}
	if removedBy.Valid {
		m.RemovedBy = removedBy.String
	}
	m.MediaIDs = []string{}
	return &m, nil
}

// History returns messages in a page.
//
// beforeSeq pages backwards through history; afterSeq pages forwards to fill a
// gap. The two are mutually exclusive so a caller cannot ask for a direction
// that is neither.
func (s *Store) History(ctx context.Context, spaceID, viewerID string, beforeSeq, afterSeq int64, limit int) ([]Message, bool, error) {
	if limit <= 0 {
		limit = DefaultPageSize
	}
	if limit > MaxPageSize {
		limit = MaxPageSize
	}
	if beforeSeq > 0 && afterSeq > 0 {
		return nil, false, fmt.Errorf("不能同时指定 before_seq 与 after_seq")
	}

	var (
		rows *sql.Rows
		err  error
	)
	base := `
SELECT m.id, m.seq, m.author_id, COALESCE(u.display_name,''), m.client_message_id, m.kind, m.text,
       m.sent_at, m.recalled_at, m.removed_by, m.version
FROM chat_messages m
LEFT JOIN users u ON u.id = m.author_id
JOIN chat_rooms r ON r.id = m.room_id
WHERE r.space_id = ?`
	switch {
	case beforeSeq > 0:
		rows, err = s.db.QueryContext(ctx, base+` AND m.seq < ? ORDER BY m.seq DESC LIMIT ?`,
			spaceID, beforeSeq, limit+1)
	case afterSeq > 0:
		rows, err = s.db.QueryContext(ctx, base+` AND m.seq > ? ORDER BY m.seq ASC LIMIT ?`,
			spaceID, afterSeq, limit+1)
	default:
		// No cursor: the most recent page, so a fresh client sees current talk.
		rows, err = s.db.QueryContext(ctx, base+` ORDER BY m.seq DESC LIMIT ?`, spaceID, limit+1)
	}
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()

	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows, s)
		if err != nil {
			return nil, false, err
		}
		out = append(out, *m)
	}
	if err := rows.Err(); err != nil {
		return nil, false, err
	}

	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	if err := s.attachMedia(ctx, out); err != nil {
		return nil, false, err
	}

	// Descending queries are reversed so the caller always receives ascending
	// sequence order, which the UI renders top to bottom.
	if beforeSeq > 0 || (beforeSeq == 0 && afterSeq == 0) {
		for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
			out[i], out[j] = out[j], out[i]
		}
	}
	return out, hasMore, nil
}

func (s *Store) attachMedia(ctx context.Context, msgs []Message) error {
	if len(msgs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(msgs))
	for _, m := range msgs {
		ids = append(ids, m.ID)
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.db.QueryContext(ctx, fmt.Sprintf(`
SELECT message_id, media_id FROM message_media
WHERE message_id IN (%s) ORDER BY message_id, position`, placeholders(len(ids))), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	byID := map[string]*Message{}
	for i := range msgs {
		byID[msgs[i].ID] = &msgs[i]
	}
	for rows.Next() {
		var mid, mediaID string
		if err := rows.Scan(&mid, &mediaID); err != nil {
			return err
		}
		if m, ok := byID[mid]; ok {
			m.MediaIDs = append(m.MediaIDs, mediaID)
		}
	}
	return rows.Err()
}

// Recall retracts an author's own message within the allowed window.
//
// The body is cleared and the recall timestamp recorded, so later reads cannot
// recover the text. Content already downloaded to another device cannot be
// un-downloaded, which the interface documents.
func (s *Store) Recall(ctx context.Context, spaceID, actorID string, isOwner bool, messageID string) (*Message, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var (
		author, sentAt, spaceCheck string
		recalledAt                 sql.NullString
		version                    int
	)
	err = tx.QueryRowContext(ctx, `
SELECT m.author_id, m.sent_at, m.recalled_at, m.version, r.space_id
FROM chat_messages m JOIN chat_rooms r ON r.id = m.room_id
WHERE m.id = ?`, messageID).Scan(&author, &sentAt, &recalledAt, &version, &spaceCheck)
	if errors.Is(err, sql.ErrNoRows) || spaceCheck != spaceID {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if recalledAt.Valid {
		// Already recalled: idempotent success.
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return s.GetMessageByID(ctx, spaceID, messageID)
	}

	now := s.now().UTC()
	if author != actorID {
		// Only the owner may remove someone else's message, and that is an
		// administrative action rather than a recall.
		return nil, ErrNotAuthor
	}
	sent, perr := time.Parse(iso, sentAt)
	if perr == nil && now.Sub(sent) > RecallWindow {
		return nil, fmt.Errorf("%w: 仅可在发送后 %d 秒内撤回", ErrRecallExpired, int(RecallWindow.Seconds()))
	}
	_ = isOwner

	if _, err := tx.ExecContext(ctx, `
UPDATE chat_messages SET recalled_at = ?, text = '', version = version + 1 WHERE id = ?`,
		now.Format(iso), messageID); err != nil {
		return nil, err
	}
	// Attachment links are dropped so the files become collectable.
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_media WHERE message_id = ?`, messageID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM media_refs WHERE entity_type = 'message' AND entity_id = ?`, messageID); err != nil {
		return nil, err
	}
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityMessage, messageID, version+1,
		synclog.ActionRecalled, synclog.AudienceSpace, "", nil); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetMessageByID(ctx, spaceID, messageID)
}

// AdminRemove lets the owner remove any message, recorded as an administrative
// action rather than disguised as an author recall.
func (s *Store) AdminRemove(ctx context.Context, spaceID, ownerID string, isOwner bool, messageID, reason string) (*Message, error) {
	if !isOwner {
		return nil, ErrNotAllowed
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var (
		version    int
		removedBy  sql.NullString
		spaceCheck string
	)
	err = tx.QueryRowContext(ctx, `
SELECT m.version, m.removed_by, r.space_id
FROM chat_messages m JOIN chat_rooms r ON r.id = m.room_id
WHERE m.id = ?`, messageID).Scan(&version, &removedBy, &spaceCheck)
	if errors.Is(err, sql.ErrNoRows) || spaceCheck != spaceID {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if removedBy.Valid {
		if err := tx.Commit(); err != nil {
			return nil, err
		}
		return s.GetMessageByID(ctx, spaceID, messageID)
	}

	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx, `
UPDATE chat_messages SET recalled_at = ?, removed_by = ?, text = '', version = version + 1
WHERE id = ?`, now, ownerID, messageID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM message_media WHERE message_id = ?`, messageID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM media_refs WHERE entity_type = 'message' AND entity_id = ?`, messageID); err != nil {
		return nil, err
	}
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityMessage, messageID, version+1,
		synclog.ActionRecalled, synclog.AudienceSpace, "", map[string]any{"by_owner": true}); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
INSERT INTO audit_logs (id, space_id, actor_id, action, target_type, target_id, details, created_at)
VALUES (?,?,?,?,?,?,?,?)`,
		uuid.NewString(), spaceID, ownerID, "MESSAGE_REMOVED", "chat_message", messageID, reason, now); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetMessageByID(ctx, spaceID, messageID)
}

// SetReadState advances the caller's read cursor.
//
// The cursor only moves forward: loading an older page must not mark newer
// messages unread, and a late-arriving request for an earlier position must not
// undo progress.
func (s *Store) SetReadState(ctx context.Context, spaceID, userID string, lastReadSeq int64) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	var (
		roomID    string
		latestSeq int64
	)
	err = tx.QueryRowContext(ctx,
		`SELECT id, next_seq - 1 FROM chat_rooms WHERE space_id = ?`, spaceID).Scan(&roomID, &latestSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrRoomMissing
	}
	if err != nil {
		return 0, err
	}
	// Clamp to what actually exists: a client cannot claim to have read
	// messages that were never sent.
	if lastReadSeq > latestSeq {
		lastReadSeq = latestSeq
	}
	if lastReadSeq < 0 {
		lastReadSeq = 0
	}

	now := s.now().UTC().Format(iso)
	if _, err := tx.ExecContext(ctx, `
INSERT INTO chat_read_states (room_id, user_id, last_read_seq, updated_at) VALUES (?,?,?,?)
ON CONFLICT (room_id, user_id) DO UPDATE
SET last_read_seq = MAX(chat_read_states.last_read_seq, excluded.last_read_seq),
    updated_at = excluded.updated_at`,
		roomID, userID, lastReadSeq, now); err != nil {
		return 0, err
	}
	var current int64
	if err := tx.QueryRowContext(ctx,
		`SELECT last_read_seq FROM chat_read_states WHERE room_id = ? AND user_id = ?`,
		roomID, userID).Scan(&current); err != nil {
		return 0, err
	}
	if err := synclog.Append(ctx, tx, spaceID, synclog.EntityReadState, userID, 0,
		synclog.ActionChanged, synclog.AudienceSpace, "", map[string]any{"last_read_seq": current}); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return current, nil
}

// ReadStates returns every member's read cursor.
func (s *Store) ReadStates(ctx context.Context, spaceID string) (map[string]int64, error) {
	room, err := s.LoadRoom(ctx, spaceID, "")
	if err != nil {
		return nil, err
	}
	return room.ReadStates, nil
}

func placeholders(n int) string {
	if n <= 0 {
		return "NULL"
	}
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

// MarshalPayload is a small helper for building event payloads.
func MarshalPayload(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}
