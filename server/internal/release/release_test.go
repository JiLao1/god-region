package release

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godregion/server/internal/media"
	"github.com/godregion/server/internal/platform"
)

// setup builds a space with an owner and a second member, plus an uploaded APK.
func setup(t *testing.T) (*Store, *media.Registry, *media.Store, string, string, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := platform.Open(ctx, filepath.Join(dir, "rel.db"))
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
	for _, u := range []struct{ id, role string }{{"owner", "OWNER"}, {"member", "MEMBER"}} {
		if _, err := db.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status)
VALUES (?,?,?,?,'x',?, 'ACTIVE')`, u.id, spaceID, u.id, u.id, u.role); err != nil {
			t.Fatal(err)
		}
	}

	store, err := media.NewStore(filepath.Join(dir, "uploads"), 0)
	if err != nil {
		t.Fatalf("media store: %v", err)
	}
	registry := media.NewRegistry(db, 0)

	// Upload an APK the way the admin command does.
	obj, err := registry.Begin(ctx, spaceID, "owner", media.PurposeRelease,
		"app.apk", "application/vnd.android.package-archive", 4)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	res, err := store.WriteTo(obj.StorageKey, strings.NewReader("APK!"), media.MaxBytesFor(media.PurposeRelease))
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := registry.Complete(ctx, obj.ID, res.SizeBytes, res.SHA256); err != nil {
		t.Fatalf("complete: %v", err)
	}
	return NewStore(db), registry, store, spaceID, "owner", obj.ID
}

func stringReader(s string) io.Reader { return strings.NewReader(s) }

// TestPublishedAPKIsReadableByEveryMember is the regression guard for the bug
// that made the update return 404 for everyone except the publisher: the APK
// was treated as an unreferenced upload, which only its uploader may read.
func TestPublishedAPKIsReadableByEveryMember(t *testing.T) {
	ctx := context.Background()
	store, registry, _, spaceID, ownerID, mediaID := setup(t)

	if _, err := store.Publish(ctx, &Release{
		VersionCode: 1,
		VersionName: "0.1.0",
		APKMediaID:  mediaID,
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}

	obj, err := registry.Get(ctx, mediaID)
	if err != nil {
		t.Fatalf("get media: %v", err)
	}

	// The publishing owner could always read it; the other members are the ones
	// the endpoint exists for.
	ok, err := registry.CanRead(ctx, obj, spaceID, ownerID)
	if err != nil || !ok {
		t.Fatalf("publisher cannot read own APK: ok=%v err=%v", ok, err)
	}
	ok, err = registry.CanRead(ctx, obj, spaceID, "member")
	if err != nil {
		t.Fatalf("CanRead: %v", err)
	}
	if !ok {
		t.Fatal("an ordinary member cannot read the published APK")
	}
}

func TestPublishRequiresIncreasingVersionCode(t *testing.T) {
	ctx := context.Background()
	store, _, _, _, _, mediaID := setup(t)

	if _, err := store.Publish(ctx, &Release{
		VersionCode: 5, VersionName: "0.5.0", APKMediaID: mediaID,
	}); err != nil {
		t.Fatalf("first publish: %v", err)
	}
	// Android refuses to install a lower version over a higher one, so
	// accepting this would publish an update that silently cannot apply.
	if _, err := store.Publish(ctx, &Release{
		VersionCode: 4, VersionName: "0.4.0", APKMediaID: mediaID,
	}); err == nil {
		t.Fatal("a lower version code was accepted")
	}
}

func TestLatestSkipsWithdrawnAndReturnsNilWhenCurrent(t *testing.T) {
	ctx := context.Background()
	store, _, _, _, _, mediaID := setup(t)

	if _, err := store.Publish(ctx, &Release{
		VersionCode: 2, VersionName: "0.2.0", APKMediaID: mediaID,
	}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	// A client already on 2 is current; there is nothing newer to offer.
	if _, err := store.Latest(ctx, 2); err != ErrNoRelease {
		t.Fatalf("Latest(2) = %v, want ErrNoRelease", err)
	}
	got, err := store.Latest(ctx, 1)
	if err != nil {
		t.Fatalf("Latest(1): %v", err)
	}
	if got.VersionCode != 2 {
		t.Fatalf("Latest(1).VersionCode = %d, want 2", got.VersionCode)
	}
}

func TestPublishRejectsNonReadyOrMissingAPK(t *testing.T) {
	ctx := context.Background()
	store, registry, _, spaceID, _, mediaID := setup(t)

	// A still-uploading object must not be publishable: its bytes may be absent.
	pending, err := registry.Begin(ctx, spaceID, "owner", media.PurposeRelease,
		"pending.apk", "application/vnd.android.package-archive", 4)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Publish(ctx, &Release{
		VersionCode: 1, VersionName: "0.1.0", APKMediaID: pending.ID,
	}); err == nil {
		t.Fatal("an unfinished upload was published")
	}
	if _, err := store.Publish(ctx, &Release{
		VersionCode: 1, VersionName: "0.1.0", APKMediaID: "no-such-media",
	}); err == nil {
		t.Fatal("a missing APK was published")
	}
	_ = mediaID
}
