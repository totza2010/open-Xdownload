package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/chenbin3625/open-Xdownload/internal/jobs"
	"github.com/chenbin3625/open-Xdownload/internal/storage"
	"github.com/go-chi/chi/v5"
)

const maxSelectedPosts = 5000

func (s *Server) previewAccounts(w http.ResponseWriter, r *http.Request) {
	accounts, err := s.store.ListPreviewAccounts(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": accounts})
}

func (s *Server) startPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind  string `json:"kind"`
		Input string `json:"input"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	page, err := s.manager.StartPreview(r.Context(), req.Kind, req.Input)
	if err != nil {
		writeStorageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) morePreview(w http.ResponseWriter, r *http.Request) {
	page, err := s.manager.MorePreview(r.Context(), chi.URLParam(r, "previewID"))
	if err != nil {
		writeStorageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) previewStatus(w http.ResponseWriter, r *http.Request) {
	status, err := s.manager.PreviewStatus(r.Context(), chi.URLParam(r, "previewID"))
	if err != nil {
		writeStorageError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) recheckPreview(w http.ResponseWriter, r *http.Request) {
	if err := s.manager.RecheckPreview(chi.URLParam(r, "previewID")); err != nil {
		writeStorageError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) downloadPreview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		TweetIDs    []string            `json:"tweetIds"`
		ArchiveMode storage.ArchiveMode `json:"archiveMode"`
	}
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.TweetIDs) == 0 || len(req.TweetIDs) > maxSelectedPosts {
		writeError(w, http.StatusBadRequest, storage.ErrValidation("请至少选择一条推文"))
		return
	}
	job, err := s.manager.DownloadPreview(r.Context(), chi.URLParam(r, "previewID"), req.TweetIDs, req.ArchiveMode)
	if err != nil {
		writeStorageError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, job)
}

// scheduleUserRequest names one account by handle and, when known, numeric ID.
type scheduleUserRequest struct {
	ScreenName string                      `json:"screenName"`
	UserID     string                      `json:"userId"`
	Item       storage.ArchiveScheduleItem `json:"item"`
}

func (s *Server) addScheduleUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var req scheduleUserRequest
	if err := decodeJSON(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	name := storage.NormalizeUserTarget(req.ScreenName)
	if name == "" {
		writeError(w, http.StatusBadRequest, storage.ErrValidation("用户不能为空"))
		return
	}
	req.Item.Input = name
	schedule, err := s.store.AddArchiveScheduleUser(r.Context(), id, req.Item, []string{req.UserID})
	s.writeScheduleEdit(w, schedule, err)
}

func (s *Server) removeScheduleUser(w http.ResponseWriter, r *http.Request) {
	id, err := parseID(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	names := []string{r.URL.Query().Get("screenName"), r.URL.Query().Get("userId")}
	if strings.TrimSpace(strings.Join(names, "")) == "" {
		writeError(w, http.StatusBadRequest, storage.ErrValidation("用户不能为空"))
		return
	}
	schedule, err := s.store.RemoveArchiveScheduleUser(r.Context(), id, names)
	s.writeScheduleEdit(w, schedule, err)
}

func (s *Server) writeScheduleEdit(w http.ResponseWriter, schedule storage.ArchiveSchedule, err error) {
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = storage.ErrNotFound("计划不存在", err)
		}
		writeStorageError(w, err)
		return
	}
	s.publish(jobs.Event{Type: "archive_schedule.updated", Payload: schedule})
	writeJSON(w, http.StatusOK, schedule)
}
