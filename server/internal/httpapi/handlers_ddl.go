package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/godregion/server/internal/ddl"
)

func (s *Server) handleListDDL(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	tasks, err := s.ddl.List(r.Context(), p.SpaceID)
	if err != nil {
		s.writeDDLError(w, r, err)
		return
	}
	writeData(w, http.StatusOK, tasks)
}
func (s *Server) handleCreateDDL(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var in ddl.Input
	if err := decodeJSON(w, r, &in); err != nil {
		writeError(w, r, 400, "BAD_REQUEST", "请求格式无效", nil)
		return
	}
	task, err := s.ddl.Create(r.Context(), p.SpaceID, p.UserID, in)
	if err != nil {
		s.writeDDLError(w, r, err)
		return
	}
	s.notify(p.SpaceID, "ddl", task.ID, "CREATED", task.Version)
	writeData(w, 201, task)
}
func (s *Server) handleEditDDL(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body struct {
		ddl.Input
		BaseVersion int `json:"base_version"`
	}
	if err := decodeJSON(w, r, &body); err != nil || body.BaseVersion < 1 {
		writeError(w, r, http.StatusBadRequest, "BAD_REQUEST", "缺少 DDL 版本或请求格式无效", nil)
		return
	}
	task, changed, err := s.ddl.Edit(r.Context(), p.SpaceID, p.UserID, chi.URLParam(r, "id"), body.BaseVersion, body.Input)
	if err != nil {
		s.writeDDLError(w, r, err)
		return
	}
	if changed {
		s.notify(p.SpaceID, "ddl", task.ID, "UPDATED", task.Version)
	}
	writeData(w, http.StatusOK, task)
}

func (s *Server) handleCompleteDDL(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	var body struct {
		Completed *bool `json:"completed"`
	}
	if err := decodeJSON(w, r, &body); err != nil || body.Completed == nil {
		writeError(w, r, 400, "BAD_REQUEST", "请指定完成状态", nil)
		return
	}
	task, err := s.ddl.Complete(r.Context(), p.SpaceID, p.UserID, chi.URLParam(r, "id"), *body.Completed)
	if err != nil {
		s.writeDDLError(w, r, err)
		return
	}
	s.notify(p.SpaceID, "ddl", task.ID, "UPDATED", task.Version)
	writeData(w, 200, task)
}
func (s *Server) handleDeleteDDL(w http.ResponseWriter, r *http.Request) {
	p, _ := principalFrom(r.Context())
	id := chi.URLParam(r, "id")
	if err := s.ddl.Delete(r.Context(), p.SpaceID, p.UserID, id, p.IsOwner()); err != nil {
		s.writeDDLError(w, r, err)
		return
	}
	s.notify(p.SpaceID, "ddl", id, "DELETED", 0)
	writeData(w, 200, map[string]bool{"ok": true})
}
func (s *Server) writeDDLError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ddl.ErrInvalid):
		writeError(w, r, 422, "INVALID_FIELD", err.Error(), nil)
	case errors.Is(err, ddl.ErrNotFound):
		writeError(w, r, 404, "NOT_FOUND", err.Error(), nil)
	case errors.Is(err, ddl.ErrForbidden):
		writeError(w, r, 403, "FORBIDDEN", err.Error(), nil)
	case errors.Is(err, ddl.ErrConflict):
		writeError(w, r, 409, "DDL_CONFLICT", err.Error(), nil)
	default:
		logErr(r, err)
		writeError(w, r, 500, "INTERNAL", "DDL 暂时无法更新，请稍后重试", nil)
	}
}
