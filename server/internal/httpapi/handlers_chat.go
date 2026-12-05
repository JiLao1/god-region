package httpapi

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/godregion/server/internal/chat"
	synclog "github.com/godregion/server/internal/sync"
)

func (s *Server) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	room, err := s.chat.EnsureRoom(r.Context(), p.SpaceID, "宿舍群聊")
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取群聊失败", nil)
		return
	}
	full, err := s.chat.LoadRoom(r.Context(), p.SpaceID, p.UserID)
	if err == nil {
		room = full
	}
	writeData(w, http.StatusOK, room)
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	before, _ := strconv.ParseInt(r.URL.Query().Get("before_seq"), 10, 64)
	after, _ := strconv.ParseInt(r.URL.Query().Get("after_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	msgs, hasMore, err := s.chat.History(r.Context(), p.SpaceID, p.UserID, before, after, limit)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取消息失败", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"messages": msgs,
		"has_more": hasMore,
	})
}

type sendMessageBody struct {
	ClientMessageID string   `json:"client_message_id"`
	Kind            string   `json:"kind"`
	Text            string   `json:"text"`
	MediaIDs        []string `json:"media_ids"`
}

func (s *Server) handleSendMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body sendMessageBody
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}

	msg, created, err := s.chat.Send(r.Context(), p.SpaceID, p.UserID, chat.SendInput{
		ClientMessageID: body.ClientMessageID,
		Kind:            body.Kind,
		Text:            body.Text,
		MediaIDs:        body.MediaIDs,
	})
	if err != nil {
		writeChatError(w, r, err)
		return
	}
	// Only a newly stored message is announced; a retry that returned the
	// original must not produce a second hint.
	if created {
		s.notify(p.SpaceID, synclog.EntityMessage, msg.ID, synclog.ActionCreated, msg.Version)
		if s.hub != nil {
			s.hub.Notify(p.SpaceID, synclog.EntityMessage, msg.ID, synclog.ActionCreated, msg.Version, msg.Seq)
		}
	}
	writeData(w, http.StatusOK, map[string]any{"message": msg, "created": created})
}

func (s *Server) handleRecallMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	msg, err := s.chat.Recall(r.Context(), p.SpaceID, p.UserID, p.IsOwner(), chi.URLParam(r, "id"))
	if err != nil {
		writeChatError(w, r, err)
		return
	}
	s.notify(p.SpaceID, synclog.EntityMessage, msg.ID, synclog.ActionRecalled, msg.Version)
	writeData(w, http.StatusOK, msg)
}

func (s *Server) handleAdminRemoveMessage(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	msg, err := s.chat.AdminRemove(r.Context(), p.SpaceID, p.UserID, p.IsOwner(),
		chi.URLParam(r, "id"), body.Reason)
	if err != nil {
		writeChatError(w, r, err)
		return
	}
	s.notify(p.SpaceID, synclog.EntityMessage, msg.ID, synclog.ActionRecalled, msg.Version)
	writeData(w, http.StatusOK, msg)
}

func (s *Server) handleSetReadState(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body struct {
		LastReadSeq int64 `json:"last_read_seq"`
	}
	if err := decodeJSON(w, r, &body); err != nil {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	seq, err := s.chat.SetReadState(r.Context(), p.SpaceID, p.UserID, body.LastReadSeq)
	if err != nil {
		writeChatError(w, r, err)
		return
	}
	// Read receipts are shared so others can see "2/3 已读".
	s.notify(p.SpaceID, synclog.EntityReadState, p.UserID, synclog.ActionChanged, 0)
	writeData(w, http.StatusOK, map[string]any{"last_read_seq": seq})
}

// handleSync returns events after a cursor.
func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))

	// A cursor older than the retained window cannot be replayed, and returning
	// an empty page would look like a successful sync that lost everything.
	minCursor, err := s.sync.MinCursor(r.Context(), p.SpaceID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取同步状态失败", nil)
		return
	}
	if after > 0 && minCursor > 0 && after < minCursor-1 {
		writeError(w, r, http.StatusGone, "SYNC_CURSOR_EXPIRED",
			"同步游标已过期，需要重建本地缓存", map[string]any{"min_cursor": minCursor})
		return
	}

	events, cursor, err := s.sync.Read(r.Context(), p.SpaceID, p.UserID, p.Role, after, limit)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取同步事件失败", nil)
		return
	}
	writeData(w, http.StatusOK, map[string]any{
		"events":      events,
		"next_cursor": cursor.Next,
		"has_more":    cursor.HasMore,
		"head_cursor": cursor.Head,
	})
}

func (s *Server) handleAdminStatus(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	media, err := s.mediaDB.Stats(r.Context(), p.SpaceID)
	if err != nil {
		logErr(r, err)
		writeError(w, r, http.StatusInternalServerError, "INTERNAL", "读取状态失败", nil)
		return
	}
	stats := map[string]any{"media": media}
	if s.hub != nil {
		stats["connections"] = s.hub.Stats()
	}
	minCursor, _ := s.sync.MinCursor(r.Context(), p.SpaceID)
	stats["min_event_cursor"] = minCursor
	writeData(w, http.StatusOK, stats)
}

// writeChatError maps chat domain errors onto status codes.
func writeChatError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, chat.ErrNotFound), errors.Is(err, chat.ErrRoomMissing):
		writeError(w, r, http.StatusNotFound, "NOT_FOUND", err.Error(), nil)
	case errors.Is(err, chat.ErrRecallExpired):
		writeError(w, r, http.StatusConflict, "RECALL_EXPIRED", err.Error(), nil)
	case errors.Is(err, chat.ErrNotAuthor), errors.Is(err, chat.ErrNotAllowed):
		writeError(w, r, http.StatusForbidden, "FORBIDDEN", err.Error(), nil)
	case errors.Is(err, chat.ErrBadKind), errors.Is(err, chat.ErrEmptyMessage),
		errors.Is(err, chat.ErrTooLong):
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
	default:
		writeError(w, r, http.StatusUnprocessableEntity, "INVALID_FIELD", err.Error(), nil)
	}
}
