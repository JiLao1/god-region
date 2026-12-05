package ddl

import (
	"context"
	"slices"

	synclog "github.com/godregion/server/internal/sync"
)

// Edit belongs to the author. Retained assignee rows are left untouched so
// descriptions and deadline changes never erase member progress.
func (s *Store) Edit(ctx context.Context, space, author, id string, baseVersion int, in Input) (*Task, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	current, err := readTask(ctx, tx, space, id)
	if err != nil {
		return nil, false, err
	}
	if current.AuthorID != author {
		return nil, false, ErrForbidden
	}
	in, err = s.normalize(in, current.DueAt)
	if err != nil {
		return nil, false, err
	}
	currentIDs := make([]string, 0, len(current.Assignees))
	for _, a := range current.Assignees {
		currentIDs = append(currentIDs, a.UserID)
	}
	if in.CourseName == current.CourseName && in.Title == current.Title &&
		in.Notes == current.Notes && in.DueAt == current.DueAt && slices.Equal(in.MemberIDs, currentIDs) {
		// The acknowledgement may have been lost after the edit committed.
		return current, false, nil
	}
	if current.Version != baseVersion {
		return nil, false, ErrConflict
	}

	var added []string
	for _, id := range in.MemberIDs {
		if !slices.Contains(currentIDs, id) {
			added = append(added, id)
		}
	}
	if err := validateMembers(ctx, tx, space, added); err != nil {
		return nil, false, err
	}
	for _, user := range currentIDs {
		if !slices.Contains(in.MemberIDs, user) {
			if _, err = tx.ExecContext(ctx, `DELETE FROM ddl_assignees WHERE task_id=? AND user_id=?`, id, user); err != nil {
				return nil, false, err
			}
		}
	}
	for _, user := range added {
		if _, err = tx.ExecContext(ctx, `INSERT INTO ddl_assignees(task_id,user_id) VALUES(?,?)`, id, user); err != nil {
			return nil, false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
UPDATE ddl_tasks SET course_name=?,title=?,notes=?,due_at=?,version=version+1 WHERE id=?`,
		in.CourseName, in.Title, in.Notes, in.DueAt, id); err != nil {
		return nil, false, err
	}
	if err := synclog.Append(ctx, tx, space, "ddl", id, current.Version+1, synclog.ActionUpdated,
		synclog.AudienceSpace, "", nil); err != nil {
		return nil, false, err
	}
	task, err := readTask(ctx, tx, space, id)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return task, true, nil
}
