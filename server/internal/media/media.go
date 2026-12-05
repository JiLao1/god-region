// Package media stores uploaded bytes on disk and records them in the database.
//
// Files are addressed by an opaque storage key, never by their original name:
// a user-supplied name must not be able to influence a filesystem path.
package media

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Limits from the interface contract.
const (
	// MaxImageBytes caps one image after the client-side compression pass.
	MaxImageBytes = 8 << 20 // 8 MiB
	// MaxAvatarBytes caps one avatar.
	//
	// Far below the general image limit on purpose: an avatar is drawn at 52dp
	// at the largest, so a multi-megabyte one would spend the uploader's data
	// and the space's quota on pixels nobody can see.
	MaxAvatarBytes = 1 << 20 // 1 MiB
	// MaxFileBytes caps one file attachment.
	MaxFileBytes = 20 << 20 // 20 MiB
	// MaxVoiceBytes caps one voice message.
	MaxVoiceBytes = 2 << 20 // 2 MiB
	// MaxImagesPerMessage bounds image attachments on a chat message.
	MaxImagesPerMessage = 4
	// MaxVoiceDurationMS is the 60-second cap on a voice message.
	MaxVoiceDurationMS = 60_000
	// DefaultSpaceQuotaBytes is the whole-space attachment budget.
	DefaultSpaceQuotaBytes = 2 << 30 // 2 GiB
	// MinFreeDiskBytes refuses new uploads when the disk gets this low, so the
	// host cannot be filled by this service.
	MinFreeDiskBytes = 5 << 30 // 5 GiB
	// OrphanTTL is how long an unreferenced upload is kept before collection.
	OrphanTTL = 24 * time.Hour
)

// Purpose values classify an upload so its size and type can be checked
// against the right rule rather than a single blanket limit.
const (
	PurposeImage   = "IMAGE"
	PurposeFile    = "FILE"
	PurposeVoice   = "VOICE"
	PurposeAvatar  = "AVATAR"
	PurposeRelease = "RELEASE"
)

// State values for an upload's lifecycle.
const (
	StateUploading = "UPLOADING"
	StateReady     = "READY"
	StateDeleting  = "DELETING"
	StateDeleted   = "DELETED"
)

var (
	ErrTooLarge      = errors.New("文件超出大小限制")
	ErrQuotaExceeded = errors.New("空间附件配额已满")
	ErrDiskLow       = errors.New("服务器磁盘空间不足，暂时无法上传")
	ErrNotFound      = errors.New("文件不存在")
	ErrNotReady      = errors.New("文件尚未上传完成")
	ErrBadType       = errors.New("文件类型不被支持")
)

// Object is the database record of one stored file.
type Object struct {
	ID           string `json:"id"`
	SpaceID      string `json:"space_id"`
	UploadedBy   string `json:"uploaded_by"`
	StorageKey   string `json:"-"`
	OriginalName string `json:"original_name"`
	MIME         string `json:"mime"`
	SizeBytes    int64  `json:"size_bytes"`
	SHA256       string `json:"sha256"`
	Purpose      string `json:"purpose"`
	State        string `json:"state"`
	CreatedAt    string `json:"created_at"`
}

// MaxBytesFor returns the size limit for a purpose.
func MaxBytesFor(purpose string) int64 {
	switch purpose {
	case PurposeImage:
		return MaxImageBytes
	case PurposeVoice:
		return MaxVoiceBytes
	case PurposeAvatar:
		return MaxAvatarBytes
	case PurposeRelease:
		// An APK is larger by nature and is uploaded by the owner only.
		return 200 << 20
	default:
		return MaxFileBytes
	}
}

// newStorageKey returns an opaque, collision-free key with a date prefix.
//
// The key is generated here and never derived from client input, which removes
// path traversal and name-collision concerns entirely. It is not secret: access
// is authorized against the database, not by knowing the key.
func newStorageKey(purpose string) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	return fmt.Sprintf("%s/%s/%s", now.Format("2006/01"), purpose, hex.EncodeToString(buf)), nil
}

// Store writes files under a single root directory.
type Store struct {
	root     string
	quota    int64
	freeDisk func(string) (uint64, error)
}

// NewStore creates a store rooted at dir.
func NewStore(root string, quota int64) (*Store, error) {
	if quota <= 0 {
		quota = DefaultSpaceQuotaBytes
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		return nil, err
	}
	return &Store{root: root, quota: quota, freeDisk: diskFree}, nil
}

// Root returns the storage root, used by the backup routine.
func (s *Store) Root() string { return s.root }

// Resolve maps a storage key to an absolute path.
//
// Even though keys are server-generated, the resolved path is re-checked to be
// inside the root: this is the defence that must hold if a key ever comes from
// somewhere less trustworthy.
func (s *Store) Resolve(storageKey string) (string, error) {
	if storageKey == "" {
		return "", ErrNotFound
	}
	clean := filepath.Clean("/" + storageKey)
	full := filepath.Join(s.root, clean)
	rootAbs, err := filepath.Abs(s.root)
	if err != nil {
		return "", err
	}
	fullAbs, err := filepath.Abs(full)
	if err != nil {
		return "", err
	}
	if fullAbs != rootAbs && !strings.HasPrefix(fullAbs, rootAbs+string(os.PathSeparator)) {
		return "", ErrNotFound
	}
	return fullAbs, nil
}

// WriteResult reports what was stored.
type WriteResult struct {
	StorageKey string
	SizeBytes  int64
	SHA256     string
}

// Write stores bytes under a freshly minted key.
//
// Callers that already reserved a key with the registry must use WriteTo
// instead: writing to a different key would leave the recorded row pointing at
// a path with no bytes in it.
func (s *Store) Write(purpose string, r io.Reader, limit int64) (*WriteResult, error) {
	key, err := newStorageKey(purpose)
	if err != nil {
		return nil, err
	}
	return s.WriteTo(key, r, limit)
}

// WriteTo streams bytes to a temporary file, then renames it into place under
// the given key.
//
// The temporary file is invisible to readers, so a failed or truncated upload
// can never be served as if it were complete; the rename makes it visible only
// once it is whole.
func (s *Store) WriteTo(key string, r io.Reader, limit int64) (*WriteResult, error) {
	if err := s.checkCapacity(limit); err != nil {
		return nil, err
	}
	full, err := s.Resolve(key)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		return nil, err
	}

	tmp, err := os.CreateTemp(filepath.Dir(full), ".upload-*")
	if err != nil {
		return nil, err
	}
	tmpName := tmp.Name()
	// On any failure the partial file is removed rather than left behind.
	defer func() {
		if tmpName != "" {
			os.Remove(tmpName)
		}
	}()

	hasher := sha256.New()
	// Read one byte beyond the limit so an oversized body is detected rather
	// than silently truncated to exactly the limit.
	limited := io.LimitReader(r, limit+1)
	written, err := io.Copy(io.MultiWriter(tmp, hasher), limited)
	if err != nil {
		tmp.Close()
		return nil, err
	}
	if written > limit {
		tmp.Close()
		return nil, fmt.Errorf("%w: 上限 %d 字节", ErrTooLarge, limit)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(tmpName, full); err != nil {
		return nil, err
	}
	tmpName = "" // renamed successfully; nothing to clean up

	return &WriteResult{
		StorageKey: key,
		SizeBytes:  written,
		SHA256:     hex.EncodeToString(hasher.Sum(nil)),
	}, nil
}

// checkCapacity refuses writes that would exhaust the disk.
func (s *Store) checkCapacity(need int64) error {
	free, err := s.freeDisk(s.root)
	if err != nil {
		// Failing open on a stat error would risk filling the disk; the safer
		// default is to refuse the upload and surface the problem.
		return fmt.Errorf("检查磁盘空间失败: %w", err)
	}
	if int64(free) < need+MinFreeDiskBytes {
		return ErrDiskLow
	}
	return nil
}

// Open returns the stored file for streaming, and its size.
func (s *Store) Open(storageKey string) (*os.File, error) {
	full, err := s.Resolve(storageKey)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full)
	if os.IsNotExist(err) {
		return nil, ErrNotFound
	}
	return f, err
}

// Remove deletes the bytes for a storage key. A missing file is not an error,
// so a retried cleanup succeeds.
func (s *Store) Remove(storageKey string) error {
	full, err := s.Resolve(storageKey)
	if err != nil {
		return err
	}
	if err := os.Remove(full); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// ValidateImageMIME accepts only the image formats the app actually produces.
//
// The declared MIME type is a hint from the client; the real check is that the
// bytes decode, which the caller performs. Rejecting unknown types here keeps
// obviously wrong uploads from reaching the decoder.
func ValidateImageMIME(mime string) error {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/jpeg", "image/png", "image/webp", "image/heic", "image/heif":
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrBadType, mime)
	}
}

// ValidateVoiceMIME accepts the contract's voice encoding.
func ValidateVoiceMIME(mime string) error {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "audio/mp4", "audio/aac", "audio/m4a", "audio/x-m4a":
		return nil
	default:
		return fmt.Errorf("%w: %s", ErrBadType, mime)
	}
}

// SanitizeFilename makes a client-supplied name safe to display and store.
//
// The result is used for presentation only — the bytes live under a generated
// key — but a name containing a path separator or control character would still
// be confusing or dangerous in a Content-Disposition header.
func SanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "unnamed"
	}
	// Strip any directory component the client may have included.
	name = filepath.Base(filepath.Clean("/" + strings.ReplaceAll(name, "\\", "/")))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r < 0x20 || r == 0x7f:
			continue // control characters
		case r == '/' || r == '\\' || r == '"' || r == '\'':
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if out == "" || out == "." || out == ".." {
		return "unnamed"
	}
	if len([]rune(out)) > 120 {
		runes := []rune(out)
		out = string(runes[:120])
	}
	return out
}
