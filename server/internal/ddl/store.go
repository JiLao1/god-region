// Package ddl stores shared assignments and each assigned member's own progress.
package ddl

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	synclog "github.com/godregion/server/internal/sync"
	"github.com/google/uuid"
)

var (
	ErrInvalid   = errors.New("DDL 内容无效")
	ErrNotFound  = errors.New("DDL 不存在或已删除")
	ErrForbidden = errors.New("没有执行此操作的权限")
	ErrConflict  = errors.New("DDL 已被更新，请刷新后重试")
)

const stamp = "2006-01-02T15:04:05.000Z"

type Assignee struct {
	UserID      string `json:"user_id"`
	DisplayName string `json:"display_name"`
	CompletedAt string `json:"completed_at"`
}

type Task struct {
	ID         string     `json:"id"`
	AuthorID   string     `json:"author_id"`
	AuthorName string     `json:"author_name"`
	CourseName string     `json:"course_name"`
	Title      string     `json:"title"`
	Notes      string     `json:"notes"`
	DueAt      string     `json:"due_at"`
	CreatedAt  string     `json:"created_at"`
	Version    int        `json:"version"`
	Assignees  []Assignee `json:"assignees"`
}

type Input struct {
	ClientID   string   `json:"client_id"`
	CourseName string   `json:"course_name"`
	Title      string   `json:"title"`
	Notes      string   `json:"notes"`
	DueAt      string   `json:"due_at"`
	MemberIDs  []string `json:"member_ids"`
}

type Store struct {
	db  *sql.DB
	now func() time.Time
}

func NewStore(db *sql.DB) *Store { return &Store{db: db, now: time.Now} }

func (s *Store) normalize(in Input, previousDeadline string) (Input, error) {
	in.CourseName, in.Title, in.Notes = strings.TrimSpace(in.CourseName), strings.TrimSpace(in.Title), strings.TrimSpace(in.Notes)
	if len([]rune(in.CourseName)) < 1 || len([]rune(in.CourseName)) > 100 || len([]rune(in.Title)) < 1 || len([]rune(in.Title)) > 200 || len([]rune(in.Notes)) > 4000 {
		return in, fmt.Errorf("%w: 请填写课程和作业名称（课程最多100字，作业最多200字，说明最多4000字）", ErrInvalid)
	}
	due, err := time.Parse(time.RFC3339Nano, in.DueAt)
	if err != nil {
		return in, fmt.Errorf("%w: 截止时间格式无效", ErrInvalid)
	}
	in.DueAt = due.UTC().Format(stamp)
	if in.DueAt != previousDeadline && !due.After(s.now()) {
		return in, fmt.Errorf("%w: 新截止时间必须晚于现在", ErrInvalid)
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, id := range in.MemberIDs {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > 32 {
		return in, fmt.Errorf("%w: 至少选择一位成员", ErrInvalid)
	}
	sort.Strings(ids)
	in.MemberIDs = ids
	return in, nil
}

func validateMembers(ctx context.Context, tx *sql.Tx, space string, ids []string) error {
	for _, id := range ids {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM users WHERE id=? AND space_id=? AND status='ACTIVE'`, id, space).Scan(&n); err != nil {
			return err
		}
		if n != 1 {
			return fmt.Errorf("%w: 所选成员不存在、已停用或不属于本空间", ErrInvalid)
		}
	}
	return nil
}

// A client id makes retrying a timed-out publish return the same task.
func (s *Store) Create(ctx context.Context, space, author string, in Input) (*Task, error) {
	if in.ClientID == "" || len(in.ClientID) > 64 {
		return nil, fmt.Errorf("%w: 缺少有效的发布标识", ErrInvalid)
	}
	// Look up retries before validating the date: the first attempt may have
	// succeeded just before its deadline, while its acknowledgement was lost.
	raw, _ := json.Marshal(in)
	requestHash := fmt.Sprintf("%x", sha256.Sum256(raw))
	var existing, storedHash string
	err := s.db.QueryRowContext(ctx, `SELECT id,request_hash FROM ddl_tasks WHERE space_id=? AND author_id=? AND client_id=? AND deleted_at IS NULL`, space, author, in.ClientID).Scan(&existing, &storedHash)
	if err == nil {
		if storedHash != requestHash {
			return nil, ErrConflict
		}
		return s.Get(ctx, space, existing)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	in, err = s.normalize(in, "")
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err = validateMembers(ctx, tx, space, in.MemberIDs); err != nil {
		return nil, err
	}
	id := uuid.NewString()
	result, err := tx.ExecContext(ctx, `INSERT INTO ddl_tasks(id,space_id,author_id,client_id,course_name,title,notes,due_at,created_at,request_hash,version) VALUES(?,?,?,?,?,?,?,?,?,?,1) ON CONFLICT(space_id,author_id,client_id) DO NOTHING`, id, space, author, in.ClientID, in.CourseName, in.Title, in.Notes, in.DueAt, s.now().UTC().Format(stamp), requestHash)
	if err != nil {
		return nil, err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		if err = tx.QueryRowContext(ctx, `SELECT id,request_hash FROM ddl_tasks WHERE space_id=? AND author_id=? AND client_id=? AND deleted_at IS NULL`, space, author, in.ClientID).Scan(&existing, &storedHash); err != nil {
			return nil, ErrConflict
		}
		if storedHash != requestHash {
			return nil, ErrConflict
		}
		if err = tx.Commit(); err != nil {
			return nil, err
		}
		return s.Get(ctx, space, existing)
	}
	for _, member := range in.MemberIDs {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ddl_assignees(task_id,user_id) VALUES(?,?)`, id, member); err != nil {
			return nil, err
		}
	}
	if err = synclog.Append(ctx, tx, space, "ddl", id, 1, synclog.ActionCreated, synclog.AudienceSpace, "", nil); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, space, id)
}

func (s *Store) List(ctx context.Context, space string) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.id,d.author_id,u.display_name,d.course_name,d.title,d.notes,d.due_at,d.created_at,d.version FROM ddl_tasks d JOIN users u ON u.id=d.author_id WHERE d.space_id=? AND d.deleted_at IS NULL ORDER BY d.due_at,d.id`, space)
	if err != nil {
		return nil, err
	}
	out := []Task{}
	for rows.Next() {
		var t Task
		if err = rows.Scan(&t.ID, &t.AuthorID, &t.AuthorName, &t.CourseName, &t.Title, &t.Notes, &t.DueAt, &t.CreatedAt, &t.Version); err != nil {
			rows.Close()
			return nil, err
		}
		t.Assignees = []Assignee{}
		out = append(out, t)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	// Close the task cursor before querying progress: SQLite uses one connection.
	progress, err := s.db.QueryContext(ctx, `SELECT a.task_id,a.user_id,u.display_name,COALESCE(a.completed_at,'') FROM ddl_assignees a JOIN users u ON u.id=a.user_id JOIN ddl_tasks d ON d.id=a.task_id WHERE d.space_id=? AND d.deleted_at IS NULL ORDER BY a.user_id`, space)
	if err != nil {
		return nil, err
	}
	defer progress.Close()
	index := map[string]int{}
	for i, t := range out {
		index[t.ID] = i
	}
	for progress.Next() {
		var id string
		var a Assignee
		if err = progress.Scan(&id, &a.UserID, &a.DisplayName, &a.CompletedAt); err != nil {
			return nil, err
		}
		if i, ok := index[id]; ok {
			out[i].Assignees = append(out[i].Assignees, a)
		}
	}
	return out, progress.Err()
}

type taskReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readTask(ctx context.Context, db taskReader, space, id string) (*Task, error) {
	t := Task{ID: id, Assignees: []Assignee{}}
	err := db.QueryRowContext(ctx, `
SELECT d.author_id,u.display_name,d.course_name,d.title,d.notes,d.due_at,d.created_at,d.version
FROM ddl_tasks d JOIN users u ON u.id=d.author_id
WHERE d.space_id=? AND d.id=? AND d.deleted_at IS NULL`, space, id).
		Scan(&t.AuthorID, &t.AuthorName, &t.CourseName, &t.Title, &t.Notes, &t.DueAt, &t.CreatedAt, &t.Version)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := db.QueryContext(ctx, `
SELECT a.user_id,u.display_name,COALESCE(a.completed_at,'')
FROM ddl_assignees a JOIN users u ON u.id=a.user_id
WHERE a.task_id=? ORDER BY a.user_id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var a Assignee
		if err := rows.Scan(&a.UserID, &a.DisplayName, &a.CompletedAt); err != nil {
			return nil, err
		}
		t.Assignees = append(t.Assignees, a)
	}
	return &t, rows.Err()
}

func (s *Store) Get(ctx context.Context, space, id string) (*Task, error) {
	return readTask(ctx, s.db, space, id)
}

// Completion belongs to the authenticated assignee; even the author cannot
// complete an assignment on another member's behalf. Repeated taps are safe.
func (s *Store) Complete(ctx context.Context, space, user, id string, done bool) (*Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var version int
	if err = tx.QueryRowContext(ctx, `SELECT version FROM ddl_tasks WHERE id=? AND space_id=? AND deleted_at IS NULL`, id, space).Scan(&version); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	var completed sql.NullString
	if err = tx.QueryRowContext(ctx, `SELECT completed_at FROM ddl_assignees WHERE task_id=? AND user_id=?`, id, user).Scan(&completed); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrForbidden
	} else if err != nil {
		return nil, err
	}
	if completed.Valid != done {
		var at any
		if done {
			at = s.now().UTC().Format(stamp)
		}
		if _, err = tx.ExecContext(ctx, `UPDATE ddl_assignees SET completed_at=? WHERE task_id=? AND user_id=?`, at, id, user); err != nil {
			return nil, err
		}
		version++
		if _, err = tx.ExecContext(ctx, `UPDATE ddl_tasks SET version=? WHERE id=?`, version, id); err != nil {
			return nil, err
		}
		if err = synclog.Append(ctx, tx, space, "ddl", id, version, synclog.ActionUpdated, synclog.AudienceSpace, "", map[string]string{"member_id": user}); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return s.Get(ctx, space, id)
}

func (s *Store) Delete(ctx context.Context, space, user, id string, owner bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var author string
	var version int
	if err = tx.QueryRowContext(ctx, `SELECT author_id,version FROM ddl_tasks WHERE id=? AND space_id=? AND deleted_at IS NULL`, id, space).Scan(&author, &version); errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if author != user && !owner {
		return ErrForbidden
	}
	if _, err = tx.ExecContext(ctx, `UPDATE ddl_tasks SET deleted_at=?,version=version+1 WHERE id=?`, s.now().UTC().Format(stamp), id); err != nil {
		return err
	}
	if err = synclog.Append(ctx, tx, space, "ddl", id, version+1, synclog.ActionDeleted, synclog.AudienceSpace, "", nil); err != nil {
		return err
	}
	return tx.Commit()
}
