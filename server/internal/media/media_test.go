package media

import (
	"time"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/godregion/server/internal/platform"
)

func newMediaEnv(t *testing.T) (*Store, *Registry, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := platform.Open(ctx, filepath.Join(dir, "media.db"))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := platform.Migrate(ctx, db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	const spaceID = "space-1"
	if _, err := db.ExecContext(ctx, `INSERT INTO spaces (id, name) VALUES (?,?)`, spaceID, "据点"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
INSERT INTO users (id, space_id, username_normalized, display_name, password_hash, role, status)
VALUES ('alice', ?, 'alice', 'Alice', 'x', 'MEMBER', 'ACTIVE')`, spaceID); err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(filepath.Join(dir, "uploads"), 0)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	return store, NewRegistry(db, 0), spaceID
}

func TestWriteStoresBytesAndDigest(t *testing.T) {
	store, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()

	obj, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "我的照片.jpg", "image/jpeg", 100)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	content := []byte("pretend-jpeg-bytes")
	res, err := store.Write(PurposeImage, bytes.NewReader(content), MaxImageBytes)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	if res.SizeBytes != int64(len(content)) {
		t.Fatalf("size = %d, want %d", res.SizeBytes, len(content))
	}
	if res.SHA256 == "" {
		t.Fatal("no digest computed")
	}
	if err := registry.Complete(ctx, obj.ID, res.SizeBytes, res.SHA256); err != nil {
		t.Fatalf("complete: %v", err)
	}

	// The bytes must be readable and identical.
	f, err := store.Open(res.StorageKey)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer f.Close()
	got := make([]byte, len(content))
	if _, err := f.Read(got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, content) {
		t.Fatal("stored bytes differ from what was written")
	}
}

// TestStorageKeyIsNotClientControlled is the path-safety property: the on-disk
// location comes from the server, so a hostile filename cannot escape the root.
func TestStorageKeyIsNotClientControlled(t *testing.T) {
	store, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()

	hostile := []string{
		"../../../../etc/passwd",
		"..\\..\\windows\\system32\\config",
		"photo.jpg/../../../escape",
		"....//....//escape",
	}
	for _, name := range hostile {
		obj, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, name, "image/jpeg", 10)
		if err != nil {
			t.Fatalf("begin with %q: %v", name, err)
		}
		res, err := store.Write(PurposeImage, strings.NewReader("data"), MaxImageBytes)
		if err != nil {
			t.Fatal(err)
		}
		_ = obj
		full, err := store.Resolve(res.StorageKey)
		if err != nil {
			t.Fatalf("resolve %q: %v", res.StorageKey, err)
		}
		rootAbs, _ := filepath.Abs(store.Root())
		if !strings.HasPrefix(full, rootAbs+string(os.PathSeparator)) {
			t.Fatalf("key %q resolved outside the root: %s", res.StorageKey, full)
		}
	}
}

func TestResolveRejectsTraversalKeys(t *testing.T) {
	store, _, _ := newMediaEnv(t)
	for _, key := range []string{"../../etc/passwd", "/etc/passwd", "a/../../../b"} {
		full, err := store.Resolve(key)
		if err == nil {
			rootAbs, _ := filepath.Abs(store.Root())
			abs, _ := filepath.Abs(full)
			if !strings.HasPrefix(abs, rootAbs+string(os.PathSeparator)) {
				t.Fatalf("key %q escaped the root: %s", key, abs)
			}
		}
	}
}

// TestWriteRefusesOversizeContent checks the byte-level limit, which is what
// actually protects the disk; the declared size is only a hint.
func TestWriteRefusesOversizeContent(t *testing.T) {
	store, _, _ := newMediaEnv(t)
	limit := int64(1024)
	oversize := bytes.Repeat([]byte("x"), int(limit)+1)
	_, err := store.Write(PurposeFile, bytes.NewReader(oversize), limit)
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize write = %v, want ErrTooLarge", err)
	}
	// Exactly at the limit must succeed.
	exact := bytes.Repeat([]byte("x"), int(limit))
	if _, err := store.Write(PurposeFile, bytes.NewReader(exact), limit); err != nil {
		t.Fatalf("write at the limit failed: %v", err)
	}
}

func TestMaxBytesPerPurpose(t *testing.T) {
	// The limits differ per kind, so a single blanket rule would be wrong.
	if MaxBytesFor(PurposeImage) != MaxImageBytes {
		t.Error("image limit does not match the contract")
	}
	if MaxBytesFor(PurposeFile) != MaxFileBytes {
		t.Error("file limit does not match the contract")
	}
	if MaxBytesFor(PurposeVoice) != MaxVoiceBytes {
		t.Error("voice limit does not match the contract")
	}
	if !(MaxBytesFor(PurposeImage) < MaxBytesFor(PurposeFile)) {
		t.Error("images should be capped below files")
	}
}

func TestQuotaIsEnforced(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	// Shrink the quota so the check can be exercised cheaply.
	registry.quota = 100

	if _, err := registry.Begin(ctx, spaceID, "alice", PurposeFile, "a", "application/pdf", 60); err != nil {
		t.Fatalf("first begin: %v", err)
	}
	// The first reservation is still UPLOADING, so it must already count:
	// otherwise parallel uploads would each see the same free space.
	if _, err := registry.Begin(ctx, spaceID, "alice", PurposeFile, "b", "application/pdf", 60); !errors.Is(err, ErrQuotaExceeded) {
		t.Fatalf("second begin = %v, want ErrQuotaExceeded", err)
	}
}

func TestDeclaredSizeBeyondLimitRefusedAtReservation(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	// Refusing early means an oversized file never consumes bandwidth.
	if _, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "big.jpg", "image/jpeg", MaxImageBytes+1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversize declaration = %v, want ErrTooLarge", err)
	}
}

func TestUnreferencedUploadReadableOnlyByUploader(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	obj, err := registry.Begin(ctx, spaceID, "alice", PurposeFile, "draft.pdf", "application/pdf", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete(ctx, obj.ID, 10, "abc"); err != nil {
		t.Fatal(err)
	}
	loaded, err := registry.Get(ctx, obj.ID)
	if err != nil {
		t.Fatal(err)
	}

	// The uploader may read their own pending file.
	ok, err := registry.CanRead(ctx, loaded, spaceID, "alice")
	if err != nil || !ok {
		t.Fatalf("uploader cannot read own upload: ok=%v err=%v", ok, err)
	}
	// Another member may not: knowing an id is not authorization.
	ok, err = registry.CanRead(ctx, loaded, spaceID, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("another member could read an unreferenced upload")
	}
	// A different space may not either.
	ok, err = registry.CanRead(ctx, loaded, "other-space", "alice")
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("a foreign space could read the upload")
	}
}

func TestReferencedUploadReadableBySpace(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	obj, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "shared.jpg", "image/jpeg", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete(ctx, obj.ID, 10, "abc"); err != nil {
		t.Fatal(err)
	}
	// Once a message references it, the whole space may read it.
	if _, err := registry.db.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)`,
		obj.ID, "message", "msg-1", "attachment"); err != nil {
		t.Fatal(err)
	}
	loaded, err := registry.Get(ctx, obj.ID)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := registry.CanRead(ctx, loaded, spaceID, "bob")
	if err != nil {
		t.Fatal(err)
	}
	if !ok {
		t.Fatal("a referenced attachment should be readable by the space")
	}
}

func TestCancelRefusedForReferencedUpload(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	obj, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "in-use.jpg", "image/jpeg", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete(ctx, obj.ID, 10, "abc"); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.db.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)`,
		obj.ID, "post", "post-1", "image"); err != nil {
		t.Fatal(err)
	}
	// Removing a file that content already points at would break that content.
	if err := registry.Cancel(ctx, spaceID, "alice", obj.ID); err == nil {
		t.Fatal("a referenced upload was cancelled")
	}
}

// TestOrphanCollectionRespectsGracePeriod is the rule that protects a file
// uploaded just before the message that cites it.
func TestOrphanCollectionRespectsGracePeriod(t *testing.T) {
	store, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()

	// A fresh, unreferenced upload must survive.
	fresh, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "fresh.jpg", "image/jpeg", 5)
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.Write(PurposeImage, strings.NewReader("bytes"), MaxImageBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete(ctx, fresh.ID, res.SizeBytes, res.SHA256); err != nil {
		t.Fatal(err)
	}
	// Point the record at the written key so collection would remove real bytes.
	if _, err := registry.db.ExecContext(ctx,
		`UPDATE media_objects SET storage_key = ? WHERE id = ?`, res.StorageKey, fresh.ID); err != nil {
		t.Fatal(err)
	}

	n, err := registry.CollectOrphans(ctx, store, 10)
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	if n != 0 {
		t.Fatalf("collected %d fresh uploads; the grace period was not honoured", n)
	}
	if _, err := store.Open(res.StorageKey); err != nil {
		t.Fatal("fresh upload's bytes were removed")
	}

	// Age it beyond the grace period and it becomes collectable.
	old := registry.now().Add(-OrphanTTL - time.Hour)
	if _, err := registry.db.ExecContext(ctx,
		`UPDATE media_objects SET created_at = ? WHERE id = ?`,
		old.UTC().Format(iso), fresh.ID); err != nil {
		t.Fatal(err)
	}
	n, err = registry.CollectOrphans(ctx, store, 10)
	if err != nil {
		t.Fatalf("collect aged: %v", err)
	}
	if n != 1 {
		t.Fatalf("collected %d aged orphans, want 1", n)
	}
	if _, err := store.Open(res.StorageKey); err == nil {
		t.Fatal("aged orphan's bytes still on disk")
	}
}

func TestOrphanCollectionSparesReferencedFiles(t *testing.T) {
	store, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()

	obj, err := registry.Begin(ctx, spaceID, "alice", PurposeImage, "kept.jpg", "image/jpeg", 5)
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.Write(PurposeImage, strings.NewReader("bytes"), MaxImageBytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.Complete(ctx, obj.ID, res.SizeBytes, res.SHA256); err != nil {
		t.Fatal(err)
	}
	if _, err := registry.db.ExecContext(ctx,
		`UPDATE media_objects SET storage_key = ?, created_at = ? WHERE id = ?`,
		res.StorageKey, registry.now().Add(-OrphanTTL-time.Hour).UTC().Format(iso), obj.ID); err != nil {
		t.Fatal(err)
	}
	// A draw card still uses this image.
	if _, err := registry.db.ExecContext(ctx, `
INSERT INTO media_refs (media_id, entity_type, entity_id, ref_role) VALUES (?,?,?,?)`,
		obj.ID, "post", "post-old", "image"); err != nil {
		t.Fatal(err)
	}

	n, err := registry.CollectOrphans(ctx, store, 10)
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("collected %d referenced files; history would have lost its images", n)
	}
	if _, err := store.Open(res.StorageKey); err != nil {
		t.Fatal("referenced file's bytes were removed")
	}
}

func TestSanitizeFilename(t *testing.T) {
	cases := map[string]string{
		"photo.jpg":              "photo.jpg",
		"../../etc/passwd":       "passwd",
		`..\..\windows\evil.exe`: "evil.exe",
		"with\"quote.txt":        "withquote.txt",
		"":                       "unnamed",
		"..":                     "unnamed",
		"normal name.pdf":        "normal name.pdf",
	}
	for in, want := range cases {
		if got := SanitizeFilename(in); got != want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", in, got, want)
		}
	}
	// Control characters must be stripped; they would corrupt a header.
	if got := SanitizeFilename("a\x00b\x1fc.txt"); strings.ContainsAny(got, "\x00\x1f") {
		t.Errorf("control characters survived: %q", got)
	}
}

func TestValidateMIME(t *testing.T) {
	for _, m := range []string{"image/jpeg", "image/png", "image/webp", "IMAGE/JPEG"} {
		if err := ValidateImageMIME(m); err != nil {
			t.Errorf("image type %q rejected: %v", m, err)
		}
	}
	for _, m := range []string{"text/html", "application/x-executable", ""} {
		if err := ValidateImageMIME(m); err == nil {
			t.Errorf("non-image type %q accepted", m)
		}
	}
	for _, m := range []string{"audio/mp4", "audio/aac", "audio/m4a"} {
		if err := ValidateVoiceMIME(m); err != nil {
			t.Errorf("voice type %q rejected: %v", m, err)
		}
	}
	if err := ValidateVoiceMIME("video/mp4"); err == nil {
		t.Error("a video type was accepted as voice")
	}
}

func TestStatsReportsUsage(t *testing.T) {
	_, registry, spaceID := newMediaEnv(t)
	ctx := context.Background()
	if _, err := registry.Begin(ctx, spaceID, "alice", PurposeFile, "a.pdf", "application/pdf", 1234); err != nil {
		t.Fatal(err)
	}
	stats, err := registry.Stats(ctx, spaceID)
	if err != nil {
		t.Fatal(err)
	}
	if stats["object_count"] != 1 {
		t.Fatalf("object_count = %v", stats["object_count"])
	}
	if stats["used_bytes"] != int64(1234) {
		t.Fatalf("used_bytes = %v, want 1234", stats["used_bytes"])
	}
}
