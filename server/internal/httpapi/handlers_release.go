package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/godregion/server/internal/release"
)

// handleLatestRelease reports the newest build a client can upgrade to.
//
// A client that is already current receives 204 rather than an error: "no
// update" is a normal outcome, not a failure, and treating it as one would show
// a spurious error every time the app checks.
func (s *Server) handleLatestRelease(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	w.Header().Set("Cache-Control", "private, no-store")
	current, _ := strconv.Atoi(r.URL.Query().Get("current_version_code"))
	if current <= 0 {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD",
			"缺少 current_version_code", nil)
		return
	}

	rel, err := s.releases.LatestFor(r.Context(), current, p.SpaceID, p.UserID)
	if errors.Is(err, release.ErrNoRelease) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "检查更新失败", nil)
		return
	}
	writeData(w, http.StatusOK, rel)
}

// handleDownloadAPK streams the published APK.
//
// Range requests are honoured so a download can resume; a phone on a weak
// connection should not have to restart a 22 MB transfer.
func (s *Server) handleDownloadAPK(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	w.Header().Set("Cache-Control", "private, no-store")
	id := chi.URLParam(r, "id")

	rel, err := s.releases.GetFor(r.Context(), id, p.SpaceID, p.UserID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "找不到该版本", nil)
		return
	}
	// Only the published build is downloadable: a draft or withdrawn build must
	// not be reachable by guessing an id.
	if rel.Status != release.StatusPublished {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "该版本不可下载", nil)
		return
	}

	obj, err := s.mediaDB.Get(r.Context(), rel.APKMediaID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "安装包不存在", nil)
		return
	}
	// Any member may fetch a release: it is the update path for everyone.
	allowed, err := s.mediaDB.CanRead(r.Context(), obj, p.SpaceID, p.UserID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取文件失败", nil)
		return
	}
	if !allowed {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "安装包不存在", nil)
		return
	}

	f, err := s.media.Open(obj.StorageKey)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "安装包不存在", nil)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取安装包失败", nil)
		return
	}

	w.Header().Set("Content-Type", "application/vnd.android.package-archive")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// The digest is what the client verifies against, so it travels with the
	// bytes as well as in the metadata response.
	w.Header().Set("X-Checksum-SHA256", rel.SHA256)
	w.Header().Set("Content-Disposition",
		`attachment; filename="god-region-`+rel.VersionName+`.apk"`)
	http.ServeContent(w, r, "god-region.apk", info.ModTime(), f)
}

// handleListReleases returns the release history for the owner.
func (s *Server) handleListReleases(w http.ResponseWriter, r *http.Request) {
	out, err := s.releases.List(r.Context(), 20)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取版本列表失败", nil)
		return
	}
	writeData(w, http.StatusOK, out)
}
