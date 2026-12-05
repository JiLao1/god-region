package chat

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/godregion/server/internal/platform"
)

type chatEnv struct {
	store   *Store
	spaceID string
	roomID  string
	alice   string
	bob     string
}

func newChatEnv(t *testing.T) *chatEnv {
	t.Helper()
	ctx := context.Background()
	db, err := platform.Open(ctx, filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	const spaceID = "space-1"
	if _, err := db.ExecContext(ctx,
		`INSERT INTO spaces (id, name) VALUES (?,?)`, spaceID, "据点"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alice", "bob"} {
		if _, err := db.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status)
VALUES (?,?,?,?,'x','MEMBER','ACTIVE')`, id, spaceID, id, id); err != nil {
			t.Fatal(err)
		}
	}
	st := NewStore(db)
	room, err := st.EnsureRoom(ctx, spaceID, "宿舍群聊")
	if err != nil {
		t.Fatalf("ensure room: %v", err)
	}
	return &chatEnv{store: st, spaceID: spaceID, roomID: room.ID, alice: "alice", bob: "bob"}
}

func (e *chatEnv) send(t *testing.T, author, text string) *Message {
	t.Helper()
	msg, _, err := e.store.Send(context.Background(), e.spaceID, author, SendInput{
		ClientMessageID: fmt.Sprintf("cid-%s-%s", author, text),
		Kind:            KindText,
		Text:            text,
	})
	if err != nil {
		t.Fatalf("send %q: %v", text, err)
	}
	return msg
}

func TestOnlyOneRoomPerSpace(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	// Calling EnsureRoom again must return the same room, not create another.
	again, err := env.store.EnsureRoom(ctx, env.spaceID, "另一个名字")
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != env.roomID {
		t.Fatalf("a second room was created: %s vs %s", again.ID, env.roomID)
	}
	var n int
	if err := env.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_rooms`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("stored %d rooms, expected 1", n)
	}
}

func TestSendAllocatesStrictlyIncreasingSeq(t *testing.T) {
	env := newChatEnv(t)
	m1 := env.send(t, env.alice, "第一条")
	m2 := env.send(t, env.alice, "第二条")
	m3 := env.send(t, env.bob, "第三条")

	if !(m1.Seq < m2.Seq && m2.Seq < m3.Seq) {
		t.Fatalf("seq not increasing: %d, %d, %d", m1.Seq, m2.Seq, m3.Seq)
	}
	if m1.Seq != 1 {
		t.Fatalf("first seq = %d, want 1", m1.Seq)
	}
}

// TestResendReturnsOriginalMessage is the reliability rule: a client that times
// out and retries must not post twice.
func TestResendReturnsOriginalMessage(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	in := SendInput{ClientMessageID: "stable-id-1", Kind: KindText, Text: "只发一次"}

	first, created, err := env.store.Send(ctx, env.spaceID, env.alice, in)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Fatal("first send should be reported as created")
	}

	second, created2, err := env.store.Send(ctx, env.spaceID, env.alice, in)
	if err != nil {
		t.Fatalf("resend: %v", err)
	}
	if created2 {
		t.Fatal("resend was reported as a new message")
	}
	if second.ID != first.ID || second.Seq != first.Seq {
		t.Fatalf("resend produced a different message: %s/%d vs %s/%d",
			second.ID, second.Seq, first.ID, first.Seq)
	}

	var n int
	if err := env.store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM chat_messages`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("stored %d messages after a resend, expected 1", n)
	}
}

// TestConcurrentSendsGetDistinctSeq covers two devices sending at the same
// instant: sequences must stay unique and gapless.
func TestConcurrentSendsGetDistinctSeq(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()

	const n = 12
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		seqs = map[int64]bool{}
		errs []error
	)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			author := env.alice
			if i%2 == 0 {
				author = env.bob
			}
			msg, _, err := env.store.Send(ctx, env.spaceID, author, SendInput{
				ClientMessageID: fmt.Sprintf("concurrent-%d", i),
				Kind:            KindText,
				Text:            fmt.Sprintf("并发消息 %d", i),
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs = append(errs, err)
				return
			}
			if seqs[msg.Seq] {
				errs = append(errs, fmt.Errorf("duplicate seq %d", msg.Seq))
			}
			seqs[msg.Seq] = true
		}(i)
	}
	close(start)
	wg.Wait()

	if len(errs) > 0 {
		t.Fatalf("concurrent sends failed: %v", errs)
	}
	if len(seqs) != n {
		t.Fatalf("got %d distinct sequences for %d sends", len(seqs), n)
	}
	// Sequences must be exactly 1..n with no gaps or repeats.
	for i := int64(1); i <= n; i++ {
		if !seqs[i] {
			t.Fatalf("sequence %d is missing", i)
		}
	}
}

func TestRecallClearsContentWithinWindow(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	msg := env.send(t, env.alice, "这条要撤回")

	recalled, err := env.store.Recall(ctx, env.spaceID, env.alice, false, msg.ID)
	if err != nil {
		t.Fatalf("recall: %v", err)
	}
	if !recalled.Recalled {
		t.Fatal("message not marked recalled")
	}
	// The text must be gone, not merely hidden by the client.
	if recalled.Text != "" {
		t.Fatalf("recalled message kept its text: %q", recalled.Text)
	}
}

func TestRecallRefusedAfterWindow(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	msg := env.send(t, env.alice, "太晚了")

	// Age the message past the recall window.
	old := time.Now().UTC().Add(-10 * time.Minute).Format(iso)
	if _, err := env.store.db.ExecContext(ctx,
		`UPDATE chat_messages SET sent_at = ? WHERE id = ?`, old, msg.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := env.store.Recall(ctx, env.spaceID, env.alice, false, msg.ID); !errors.Is(err, ErrRecallExpired) {
		t.Fatalf("late recall = %v, want ErrRecallExpired", err)
	}
}

func TestRecallRefusedForOtherAuthorsMessage(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	msg := env.send(t, env.alice, "别人的消息")
	// Bob cannot recall Alice's message, and the owner path is a separate
	// administrative action rather than a recall.
	if _, err := env.store.Recall(ctx, env.spaceID, env.bob, false, msg.ID); !errors.Is(err, ErrNotAuthor) {
		t.Fatalf("recall by another member = %v, want ErrNotAuthor", err)
	}
}

// TestOwnerRemovalIsDistinguishedFromRecall keeps the two actions honestly
// separated: an administrative removal must not look like an author's recall.
func TestOwnerRemovalIsDistinguishedFromRecall(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	msg := env.send(t, env.alice, "违规内容")

	if _, err := env.store.AdminRemove(ctx, env.spaceID, env.bob, false, msg.ID, "非所有者"); !errors.Is(err, ErrNotAllowed) {
		t.Fatalf("non-owner removal = %v, want ErrNotAllowed", err)
	}
	removed, err := env.store.AdminRemove(ctx, env.spaceID, env.bob, true, msg.ID, "测试")
	if err != nil {
		t.Fatalf("owner removal: %v", err)
	}
	if removed.RemovedBy != env.bob {
		t.Fatalf("removed_by = %q, want bob", removed.RemovedBy)
	}
	if removed.Text != "" {
		t.Error("removed message kept its text")
	}
	// The action must be audited.
	var audits int
	if err := env.store.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM audit_logs WHERE action = 'MESSAGE_REMOVED'`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("expected 1 audit record, got %d", audits)
	}
}

func TestRecallIsIdempotent(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	msg := env.send(t, env.alice, "撤回两次")
	if _, err := env.store.Recall(ctx, env.spaceID, env.alice, false, msg.ID); err != nil {
		t.Fatal(err)
	}
	// A retry must succeed rather than erroring, so a client whose first
	// attempt timed out can safely repeat it.
	if _, err := env.store.Recall(ctx, env.spaceID, env.alice, false, msg.ID); err != nil {
		t.Fatalf("second recall: %v", err)
	}
}

func TestHistoryPaginationIsStable(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	for i := 1; i <= 25; i++ {
		env.send(t, env.alice, fmt.Sprintf("消息 %02d", i))
	}

	// The default page is the newest messages.
	page1, hasMore, err := env.store.History(ctx, env.spaceID, env.alice, 0, 0, 10)
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(page1) != 10 || !hasMore {
		t.Fatalf("page 1: %d messages hasMore=%v", len(page1), hasMore)
	}
	// Messages come back in ascending order for display.
	for i := 1; i < len(page1); i++ {
		if page1[i-1].Seq >= page1[i].Seq {
			t.Fatalf("page not ascending: %d then %d", page1[i-1].Seq, page1[i].Seq)
		}
	}
	if page1[len(page1)-1].Seq != 25 {
		t.Fatalf("newest message seq = %d, want 25", page1[len(page1)-1].Seq)
	}

	// Paging backwards must not repeat or skip.
	older, _, err := env.store.History(ctx, env.spaceID, env.alice, page1[0].Seq, 0, 10)
	if err != nil {
		t.Fatalf("older page: %v", err)
	}
	if len(older) != 10 {
		t.Fatalf("older page has %d messages", len(older))
	}
	if older[len(older)-1].Seq >= page1[0].Seq {
		t.Fatalf("older page overlaps: last=%d, next page starts at %d",
			older[len(older)-1].Seq, page1[0].Seq)
	}

	// Both directions at once is ambiguous and must be refused.
	if _, _, err := env.store.History(ctx, env.spaceID, env.alice, 10, 5, 10); err == nil {
		t.Fatal("a request with both before_seq and after_seq was accepted")
	}
}

func TestReadStateOnlyAdvances(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	for i := 0; i < 10; i++ {
		env.send(t, env.alice, fmt.Sprintf("消息 %d", i))
	}

	seq, err := env.store.SetReadState(ctx, env.spaceID, env.bob, 7)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 7 {
		t.Fatalf("read state = %d, want 7", seq)
	}
	// Loading an older page must not move the cursor backwards.
	seq, err = env.store.SetReadState(ctx, env.spaceID, env.bob, 3)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 7 {
		t.Fatalf("read state regressed to %d", seq)
	}
	// A cursor beyond what exists is clamped rather than accepted.
	seq, err = env.store.SetReadState(ctx, env.spaceID, env.bob, 999)
	if err != nil {
		t.Fatal(err)
	}
	if seq != 10 {
		t.Fatalf("read state = %d, want it clamped to 10", seq)
	}
}

func TestUnreadCountDerivedFromReadState(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		env.send(t, env.alice, fmt.Sprintf("消息 %d", i))
	}
	if _, err := env.store.SetReadState(ctx, env.spaceID, env.bob, 2); err != nil {
		t.Fatal(err)
	}
	room, err := env.store.LoadRoom(ctx, env.spaceID, env.bob)
	if err != nil {
		t.Fatal(err)
	}
	if room.UnreadCount != 3 {
		t.Fatalf("unread = %d, want 3", room.UnreadCount)
	}
	if room.LatestSeq != 5 {
		t.Fatalf("latest_seq = %d, want 5", room.LatestSeq)
	}
}

func TestMessageValidation(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()

	cases := []struct {
		name string
		in   SendInput
	}{
		{"empty text", SendInput{ClientMessageID: "a", Kind: KindText, Text: "   "}},
		{"text too long", SendInput{ClientMessageID: "b", Kind: KindText,
			Text: string(make([]rune, MaxTextRunes+1))}},
		{"image without media", SendInput{ClientMessageID: "c", Kind: KindImage}},
		{"unknown kind", SendInput{ClientMessageID: "d", Kind: "VIDEO", Text: "x"}},
		{"missing client id", SendInput{Kind: KindText, Text: "x"}},
		{"system from client", SendInput{ClientMessageID: "e", Kind: KindSystem, Text: "伪造公告"}},
		{"voice with two files", SendInput{ClientMessageID: "f", Kind: KindVoice, MediaIDs: []string{"m1", "m2"}}},
	}
	for _, tc := range cases {
		if _, _, err := env.store.Send(ctx, env.spaceID, env.alice, tc.in); err == nil {
			t.Errorf("%s: invalid message was accepted", tc.name)
		}
	}
}

func TestReferenceToForeignAttachmentRefused(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	// An attachment id that does not exist must not be attachable.
	if _, _, err := env.store.Send(ctx, env.spaceID, env.alice, SendInput{
		ClientMessageID: "with-media", Kind: KindImage, MediaIDs: []string{"no-such-media"},
	}); err == nil {
		t.Fatal("a message referenced a non-existent attachment")
	}
}

func TestTextLengthLimitBoundary(t *testing.T) {
	env := newChatEnv(t)
	ctx := context.Background()
	// Exactly at the limit must be accepted.
	text := make([]rune, MaxTextRunes)
	for i := range text {
		text[i] = '字'
	}
	if _, _, err := env.store.Send(ctx, env.spaceID, env.alice, SendInput{
		ClientMessageID: "exact", Kind: KindText, Text: string(text),
	}); err != nil {
		t.Fatalf("text of exactly %d runes rejected: %v", MaxTextRunes, err)
	}
}

func TestHubBroadcastsAndDetectsRevokedSession(t *testing.T) {
	hub := NewHub()
	ch, cancel := hub.Subscribe("space-1", "alice", "sess-1")
	defer cancel()

	hub.Broadcast("space-1", Hint{Type: "event_hint", EntityID: "m1"})
	select {
	case got := <-ch:
		if got.EntityID != "m1" {
			t.Fatalf("hint entity = %q", got.EntityID)
		}
	case <-time.After(time.Second):
		t.Fatal("no hint delivered")
	}

	// A revoked session must be disconnected at once.
	if !hub.DisconnectSession("sess-1") {
		t.Fatal("DisconnectSession reported no such session")
	}
	select {
	case _, open := <-ch:
		if open {
			t.Fatal("channel still open after disconnect")
		}
	case <-time.After(time.Second):
		t.Fatal("channel not closed after disconnect")
	}
}

// TestHubDoesNotBlockOnSlowClient protects the writer's transaction: a phone
// that stops reading must not stall everyone else.
func TestHubDoesNotBlockOnSlowClient(t *testing.T) {
	hub := NewHub()
	_, cancel := hub.Subscribe("space-1", "slow", "sess-slow")
	defer cancel()
	fast, cancelFast := hub.Subscribe("space-1", "fast", "sess-fast")
	defer cancelFast()

	// Overflow the slow client's buffer; the calls must still return promptly.
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < bufferSize*3; i++ {
			hub.Broadcast("space-1", Hint{Type: "event_hint", EntityID: "x"})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Broadcast blocked on a slow client")
	}

	// The fast client still receives something.
	select {
	case <-fast:
	case <-time.After(time.Second):
		t.Fatal("fast client received nothing")
	}
}

func TestHubDisconnectUserClosesAllTheirSessions(t *testing.T) {
	hub := NewHub()
	ch1, c1 := hub.Subscribe("space-1", "alice", "s1")
	ch2, c2 := hub.Subscribe("space-1", "alice", "s2")
	bobCh, c3 := hub.Subscribe("space-1", "bob", "s3")
	defer c1()
	defer c2()
	defer c3()

	if n := hub.DisconnectUser("alice"); n != 2 {
		t.Fatalf("disconnected %d sessions, want 2", n)
	}
	for _, ch := range []<-chan Hint{ch1, ch2} {
		select {
		case _, open := <-ch:
			if open {
				t.Error("alice's channel still open")
			}
		case <-time.After(time.Second):
			t.Error("alice's channel not closed")
		}
	}
	// Bob's connection must be untouched.
	hub.Broadcast("space-1", Hint{EntityID: "still-here"})
	select {
	case got := <-bobCh:
		if got.EntityID != "still-here" {
			t.Fatalf("bob received %q", got.EntityID)
		}
	case <-time.After(time.Second):
		t.Fatal("bob's channel was closed too")
	}
}
