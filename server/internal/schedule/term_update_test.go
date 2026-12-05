package schedule

import (
	"context"
	"errors"
	"testing"
	"time"
)

// mustDate parses a date or fails the test.
func mustDate(t *testing.T, s string) time.Time {
	t.Helper()
	d, err := time.Parse(DateLayout, s)
	if err != nil {
		t.Fatalf("parse %s: %v", s, err)
	}
	return d
}

func TestUpdateTermWeekCountCanGrow(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// A longer term is always safe: it only adds weeks that had no courses.
	_, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, realDraft(t), 0, CompletenessComplete)
	if err != nil {
		t.Fatalf("import: %v", err)
	}

	n := 20
	updated, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &n}, 1)
	if err != nil {
		t.Fatalf("grow: %v", err)
	}
	if updated.WeekCount != 20 {
		t.Fatalf("week_count = %d, want 20", updated.WeekCount)
	}
	if updated.Version != 2 {
		t.Fatalf("version = %d, want 2", updated.Version)
	}
}

// TestShrinkBelowUsedWeeksIsRefused is the rule that protects existing data:
// shrinking below weeks already referenced by a timetable would leave those
// courses pointing at weeks the term no longer contains.
func TestShrinkBelowUsedWeeksIsRefused(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// The captured timetable uses weeks up to 16.
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, realDraft(t), 0, CompletenessComplete); err != nil {
		t.Fatalf("import: %v", err)
	}
	maxUsed, err := st.MaxWeekUsed(ctx, spaceID, termID)
	if err != nil {
		t.Fatalf("max week used: %v", err)
	}
	if maxUsed != 16 {
		t.Fatalf("max week used = %d, want 16", maxUsed)
	}

	shrink := 12
	_, err = st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &shrink}, 1)
	if !errors.Is(err, ErrInvalidTerm) {
		t.Fatalf("shrink below used weeks = %v, want ErrInvalidTerm", err)
	}
	// The term must be unchanged after a refused edit.
	term, err := st.GetTerm(ctx, spaceID, termID)
	if err != nil {
		t.Fatal(err)
	}
	if term.WeekCount != 16 {
		t.Fatalf("refused edit changed week_count to %d", term.WeekCount)
	}

	// With an explicit acknowledgement the shrink is allowed.
	allowed, err := st.UpdateTerm(ctx, spaceID, termID,
		TermUpdate{WeekCount: &shrink, AllowWeekCountBelowUsed: true}, 1)
	if err != nil {
		t.Fatalf("acknowledged shrink: %v", err)
	}
	if allowed.WeekCount != 12 {
		t.Fatalf("week_count = %d, want 12", allowed.WeekCount)
	}
}

func TestShrinkToBoundaryIsAllowed(t *testing.T) {
	st, spaceID, owner, _ := newTestStore(t)
	termID, bellID := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()
	if _, err := st.ReplaceOwnSchedule(ctx, spaceID, owner, termID, bellID, realDraft(t), 0, CompletenessComplete); err != nil {
		t.Fatalf("import: %v", err)
	}
	// Exactly the highest used week is fine: no stored course is orphaned.
	exact := 16
	if _, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &exact}, 1); err != nil {
		t.Fatalf("shrink to exactly the used weeks: %v", err)
	}
}

func TestShrinkWithoutAnyImportedDataIsAllowed(t *testing.T) {
	st, spaceID, _, _ := newTestStore(t)
	termID, _ := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// Nothing imported yet, so no acknowledgement is needed.
	n := 10
	if _, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &n}, 1); err != nil {
		t.Fatalf("shrink with no data: %v", err)
	}
}

func TestUpdateTermStartMonday(t *testing.T) {
	st, spaceID, _, _ := newTestStore(t)
	termID, _ := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	// A Monday is required.
	bad := "2026-09-15" // Tuesday
	if _, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{StartMonday: &bad}, 1); !errors.Is(err, ErrInvalidTerm) {
		t.Fatalf("non-Monday start = %v, want ErrInvalidTerm", err)
	}

	good := "2026-09-21" // the following Monday
	updated, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{StartMonday: &good}, 1)
	if err != nil {
		t.Fatalf("valid start change: %v", err)
	}
	if updated.StartMonday != good {
		t.Fatalf("start_monday = %s, want %s", updated.StartMonday, good)
	}
	// Week arithmetic must follow the new anchor.
	if w, ok := updated.WeekOf(mustDate(t, "2026-09-21")); !ok || w != 1 {
		t.Fatalf("week of the new start = %d (ok=%v), want week 1", w, ok)
	}
}

func TestUpdateTermVersionConflict(t *testing.T) {
	st, spaceID, _, _ := newTestStore(t)
	termID, _ := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	n := 18
	if _, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &n}, 1); err != nil {
		t.Fatalf("first update: %v", err)
	}
	// A client still holding version 1 must be refused rather than overwriting.
	if _, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{WeekCount: &n}, 1); !errors.Is(err, TermErrVersionConflict) {
		t.Fatalf("stale update = %v, want TermErrVersionConflict", err)
	}
}

func TestUpdateTermOmittingWeekCountLeavesItAlone(t *testing.T) {
	st, spaceID, _, _ := newTestStore(t)
	termID, _ := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()

	label := "2026-2027 学年第一学期"
	updated, err := st.UpdateTerm(ctx, spaceID, termID, TermUpdate{Label: &label}, 1)
	if err != nil {
		t.Fatalf("label update: %v", err)
	}
	// Omitting week_count must not reset it: a nil pointer means "unchanged",
	// which is why the update type uses pointers rather than zero values.
	if updated.WeekCount != 16 {
		t.Fatalf("week_count changed to %d while renaming", updated.WeekCount)
	}
	if updated.Label != label {
		t.Fatalf("label = %q", updated.Label)
	}
}

func TestUpdateTermRejectsCrossSpaceAccess(t *testing.T) {
	st, spaceID, _, _ := newTestStore(t)
	termID, _ := seedTermAndBell(t, st, spaceID)
	ctx := context.Background()
	n := 20
	// A term id from another space must not be editable.
	if _, err := st.UpdateTerm(ctx, "other-space", termID, TermUpdate{WeekCount: &n}, 0); !errors.Is(err, ErrTermNotFound) {
		t.Fatalf("cross-space update = %v, want ErrTermNotFound", err)
	}
}
