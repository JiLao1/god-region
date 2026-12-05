package httpapi

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/godregion/server/internal/auth"
	"github.com/godregion/server/internal/media"
	synclog "github.com/godregion/server/internal/sync"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeData(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleReady(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		writeError(w, r, http.StatusServiceUnavailable, "NOT_READY", "数据库不可用", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]string{"status": "ready"})
}

type registerRequest struct {
	InviteCode string `json:"invite_code"`
	Username   string `json:"username"`
	Nickname   string `json:"nickname"`
	Password   string `json:"password"`
	DeviceLabel string `json:"device_label"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	member, tokens, err := s.auth.Register(r.Context(),
		req.InviteCode, req.Username, req.Nickname, req.Password, req.DeviceLabel)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeData(w, http.StatusCreated, map[string]any{
		"member": member,
		"tokens": tokens,
	})
}

type loginRequest struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	DeviceLabel string `json:"device_label"`
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	member, tokens, err := s.auth.Login(r.Context(), req.Username, req.Password, req.DeviceLabel)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, map[string]any{"member": member, "tokens": tokens})
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
	DeviceLabel  string `json:"device_label"`
}

func (s *Server) handleRefresh(w http.ResponseWriter, r *http.Request) {
	var req refreshRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	tokens, err := s.auth.Refresh(r.Context(), req.RefreshToken, req.DeviceLabel)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, tokens)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if err := s.auth.Logout(r.Context(), *p); err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "退出失败，请重试", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleLogoutAll(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	if err := s.auth.LogoutAll(r.Context(), *p); err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "退出失败，请重试", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleGetMe(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	members, err := s.auth.ListMembers(r.Context(), *p)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取资料失败", nil)
		return
	}
	for _, m := range members {
		if m.ID == p.UserID {
			writeData(w, http.StatusOK, m)
			return
		}
	}
	writeError(w, r, http.StatusNotFound, "NOT_FOUND", "找不到该账号", nil)
}

type setAvatarRequest struct {
	MediaID string `json:"media_id"`
}

// handleSetAvatar records which uploaded picture the caller wants as an avatar.
//
// The upload is validated here rather than in the store because this is where
// the media registry is available: the picture must be the caller's own upload,
// already complete, and of the avatar purpose — which is what carries the 1 MiB
// limit. Accepting any media id would let a member point their avatar at a
// 20 MiB attachment and make every other phone fetch it.
func (s *Server) handleSetAvatar(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())

	// DELETE carries no body: it is the "go back to the drawn initial" verb.
	// PUT takes the media id, and an empty one there means the same thing.
	mediaID := ""
	if r.Method != http.MethodDelete {
		var req setAvatarRequest
		if err := decodeJSON(w, r, &req); err != nil {
			writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
			return
		}
		mediaID = strings.TrimSpace(req.MediaID)
	}

	// A PUT with no media id is a request to go back to the drawn initial,
	// which is the same effect as DELETE; both are accepted so a client cannot
	// leave an avatar it can no longer clear.
	if mediaID != "" {
		obj, err := s.mediaDB.Get(r.Context(), mediaID)
		if err != nil {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "图片不存在或尚未上传完成", nil)
			return
		}
		if obj.SpaceID != p.SpaceID || obj.UploadedBy != p.UserID {
			// Same message as missing: telling a caller that someone else's
			// upload exists is a probe for other members' media ids.
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "图片不存在或尚未上传完成", nil)
			return
		}
		if obj.State != media.StateReady {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "图片尚未上传完成", nil)
			return
		}
		if obj.Purpose != media.PurposeAvatar {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "该上传不是头像用途，请重新选择图片", nil)
			return
		}
		if obj.SizeBytes > media.MaxAvatarBytes {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "头像不能超过 1 MB", nil)
			return
		}
		if err := media.ValidateImageMIME(obj.MIME); err != nil {
			writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", "头像只支持图片格式", nil)
			return
		}
	}

	m, err := s.auth.SetAvatar(r.Context(), *p, mediaID)
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
		return
	}
	s.notify(p.SpaceID, synclog.EntityMember, p.UserID, synclog.ActionUpdated, 0)
	writeData(w, http.StatusOK, m)
}

type patchMeRequest struct {
	Nickname string `json:"nickname"`
}

func (s *Server) handlePatchMe(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req patchMeRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	m, err := s.auth.UpdateProfile(r.Context(), *p, req.Nickname)
	if err != nil {
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
		return
	}
	writeData(w, http.StatusOK, m)
}

type changePasswordRequest struct {
	OldPassword string `json:"old_password"`
	NewPassword string `json:"new_password"`
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req changePasswordRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	tokens, err := s.auth.ChangePassword(r.Context(), *p, req.OldPassword, req.NewPassword)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, tokens)
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	sessions, err := s.auth.ListSessions(r.Context(), *p)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取会话失败", nil)
		return
	}
	writeData(w, http.StatusOK, sessions)
}

func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")
	if err := s.auth.RevokeSession(r.Context(), *p, id); err != nil {
		// Reported as not-found rather than forbidden so the endpoint cannot
		// be used to probe for other members' session identifiers.
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", "找不到该会话", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleListMembers(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	members, err := s.auth.ListMembers(r.Context(), *p)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取成员失败", nil)
		return
	}
	writeData(w, http.StatusOK, members)
}

type createInviteRequest struct {
	ExpiresInHours int `json:"expires_in_hours"`
}

func (s *Server) handleCreateInvite(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var req createInviteRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	ttl := auth.InviteTTL
	if req.ExpiresInHours > 0 && req.ExpiresInHours <= 24*30 {
		ttl = time.Duration(req.ExpiresInHours) * time.Hour
	}
	code, id, expiresAt, err := s.auth.CreateInvite(r.Context(), *p, ttl)
	if err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	// The plaintext code is returned exactly once.
	writeData(w, http.StatusCreated, map[string]any{
		"id":         id,
		"code":       code,
		"expires_at": expiresAt.UTC().Format("2006-01-02T15:04:05Z"),
	})
}

type disableMemberRequest struct {
	Reason string `json:"reason"`
}

func (s *Server) handleDisableMember(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")
	var req disableMemberRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	if err := s.auth.DisableMember(r.Context(), *p, id, req.Reason); err != nil {
		s.writeAuthError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, map[string]bool{"ok": true})
}

// writeAuthError maps auth domain errors onto contract status codes.
func (s *Server) writeAuthError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrInvalidCredentials),
		errors.Is(err, auth.ErrTokenInvalid),
		errors.Is(err, auth.ErrSessionRevoked),
		errors.Is(err, auth.ErrTokenReused),
		errors.Is(err, auth.ErrUserDisabled):
		// All of these are reported as unauthenticated with one message, so a
		// caller cannot tell whether an account exists or why it failed.
		writeError(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "用户名或密码不正确", nil)
	case errors.Is(err, auth.ErrInviteInvalid),
		errors.Is(err, auth.ErrSpaceFull),
		errors.Is(err, auth.ErrUsernameTaken):
		writeError(w, r, http.StatusConflict, "CONFLICT", err.Error(), nil)
	case errors.Is(err, auth.ErrNotAuthorized):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error(), nil)
	case errors.Is(err, auth.ErrPasswordTooShort),
		errors.Is(err, auth.ErrPasswordTooLong),
		errors.Is(err, auth.ErrUsernameRequired):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
	case errors.Is(err, auth.ErrSessionLimit):
		writeError(w, r, http.StatusConflict, "SESSION_LIMIT", err.Error(), nil)
	default:
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "服务器暂时无法处理该请求", nil)
	}
}
