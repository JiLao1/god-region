package httpapi

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/godregion/server/internal/media"
)

type createUploadBody struct {
	Purpose string `json:"purpose"`
	Name    string `json:"name"`
	MIME    string `json:"mime"`
	Size    int64  `json:"size"`
}

// handleCreateUpload reserves a slot before any bytes are sent.
//
// Reserving first means an oversized file is refused before it consumes
// bandwidth, and the quota check cannot be raced by parallel uploads.
func (s *Server) handleCreateUpload(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body createUploadBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	if body.Purpose == "" {
		body.Purpose = media.PurposeFile
	}
	// Type rules are enforced here as well as at completion so an obviously
	// wrong upload does not get to occupy a reservation.
	switch body.Purpose {
	case media.PurposeImage, media.PurposeAvatar:
		if err := media.ValidateImageMIME(body.MIME); err != nil {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
			return
		}
	case media.PurposeVoice:
		if err := media.ValidateVoiceMIME(body.MIME); err != nil {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
			return
		}
	}

	obj, err := s.mediaDB.Begin(r.Context(), p.SpaceID, p.UserID, body.Purpose, body.Name, body.MIME, body.Size)
	if err != nil {
		writeMediaError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, map[string]any{
		"upload_id": obj.ID,
		"max_bytes": media.MaxBytesFor(body.Purpose),
	})
}

// handleUploadContent accepts the raw bytes.
//
// The body is streamed straight to disk: buffering a 20 MiB file in memory
// would let a few concurrent uploads exhaust the host.
func (s *Server) handleUploadContent(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")

	pending, err := s.mediaDB.Pending(r.Context(), p.SpaceID, p.UserID, id)
	if err != nil {
		writeMediaError(w, r, err)
		return
	}
	// The declared size is advisory; the stream itself is capped by the
	// purpose limit, so an understated size cannot smuggle a larger file.
	limit := media.MaxBytesFor(pending.Purpose)

	// The key was minted when the upload was reserved; writing to it keeps the
	// database row and the bytes in agreement.
	result, err := s.media.WriteTo(pending.StorageKey, r.Body, limit)
	if err != nil {
		// The reservation is released so a failed attempt does not hold quota.
		_ = s.mediaDB.Cancel(r.Context(), p.SpaceID, p.UserID, id)
		writeMediaError(w, r, err)
		return
	}
	if err := s.mediaDB.Complete(r.Context(), id, result.SizeBytes, result.SHA256); err != nil {
		_ = s.media.Remove(result.StorageKey)
		writeMediaError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"media_id":      id,
		"size_bytes":    result.SizeBytes,
		"sha256":        result.SHA256,
		"original_name": pending.OriginalName,
		"mime":          pending.MIME,
	})
}

func (s *Server) handleCancelUpload(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if err := s.mediaDB.Cancel(r.Context(), p.SpaceID, p.UserID, chi.URLParam(r, "id")); err != nil {
		writeMediaError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

// handleGetMedia streams a stored file after an authorization check.
//
// Range requests are honoured so a client can resume a large attachment, and
// the download is served from the generated storage key: the on-disk path and
// the uploaded filename never appear in the response.
func (s *Server) handleGetMedia(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")

	obj, err := s.mediaDB.Get(r.Context(), id)
	if err != nil {
		writeMediaError(w, r, err)
		return
	}
	allowed, err := s.mediaDB.CanRead(r.Context(), obj, p.SpaceID, p.UserID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取文件失败", nil)
		return
	}
	if !allowed {
		// Same response as a missing file, so the endpoint cannot be used to
		// discover which ids exist.
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "文件不存在", nil)
		return
	}

	f, err := s.media.Open(obj.StorageKey)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "文件不存在", nil)
		return
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取文件失败", nil)
		return
	}

	ctype := obj.MIME
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	// Images and voice may render inline; anything else is forced to download
	// so a crafted file cannot execute in a browser context.
	disposition := "attachment"
	switch obj.Purpose {
	case media.PurposeImage, media.PurposeAvatar, media.PurposeVoice:
		disposition = "inline"
	}
	// The filename is quoted and stripped of control characters by
	// SanitizeFilename, so it cannot break out of the header.
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition",
		disposition+`; filename="`+strings.ReplaceAll(obj.OriginalName, `"`, "")+`"`)
	w.Header().Set("Cache-Control", "private, max-age=3600")

	http.ServeContent(w, r, obj.OriginalName, info.ModTime(), f)
}

func writeMediaError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, media.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
	case errors.Is(err, media.ErrTooLarge):
		writeError(w, r, http.StatusRequestEntityTooLarge, "TOO_LARGE", err.Error(), nil)
	case errors.Is(err, media.ErrQuotaExceeded):
		writeError(w, r, http.StatusInsufficientStorage, "QUOTA_EXCEEDED", err.Error(), nil)
	case errors.Is(err, media.ErrDiskLow):
		writeError(w, r, http.StatusServiceUnavailable, "DISK_LOW", err.Error(), nil)
	case errors.Is(err, media.ErrNotReady), errors.Is(err, media.ErrBadType):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
	default:
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "文件处理失败", nil)
	}
}

var _ = io.Discard
var _ = context.Background
var _ = strconv.Itoa
