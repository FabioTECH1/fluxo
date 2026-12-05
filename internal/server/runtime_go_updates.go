package server

import (
	"database/sql"
	"errors"
	"net/http"

	"fluxo/internal/services/goupdate"
	"github.com/google/uuid"
)

func goUpdateError(w http.ResponseWriter, err error) {
	code, status := "go_review_unavailable", http.StatusConflict
	switch {
	case errors.Is(err, goupdate.ErrInvalid):
		code, status = "invalid_request", http.StatusBadRequest
	case errors.Is(err, goupdate.ErrBusy):
		code = "maintenance_busy"
	case errors.Is(err, goupdate.ErrChanged):
		code = "go_review_changed"
	case errors.Is(err, sql.ErrNoRows):
		code, status = "go_operation_missing", http.StatusNotFound
	}
	phpJSON(w, status, map[string]string{"code": code, "message": err.Error()})
}

func (s *Server) goUpdateRoutes() {
	s.mux.HandleFunc("GET /api/v1/server/go/updates", func(w http.ResponseWriter, r *http.Request) {
		if len(r.URL.Query()) != 0 {
			goUpdateError(w, goupdate.ErrInvalid)
			return
		}
		state, err := goupdate.ReadStatus(r.Context())
		if err != nil {
			goUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, state)
	})
	s.mux.HandleFunc("POST /api/v1/server/go/updates/check", func(w http.ResponseWriter, r *http.Request) {
		var req struct{}
		if !decodePHPRequest(w, r, &req) {
			return
		}
		snapshot, err := s.goUpdates.Check(r.Context())
		if err != nil {
			goUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, snapshot)
	})
	s.mux.HandleFunc("POST /api/v1/server/go/updates/review", func(w http.ResponseWriter, r *http.Request) {
		var req goupdate.ReviewRequest
		if !decodePHPRequest(w, r, &req) {
			return
		}
		plan, err := s.goUpdates.Review(r.Context(), req)
		if err != nil {
			goUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, plan)
	})
	s.mux.HandleFunc("POST /api/v1/server/go/updates/apply", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			PlanID    string `json:"plan_id"`
			RequestID string `json:"request_id"`
		}
		if !decodePHPRequest(w, r, &req) {
			return
		}
		operation, err := s.goUpdates.Apply(r.Context(), req.PlanID, req.RequestID)
		if err != nil {
			goUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusAccepted, operation)
	})
	s.mux.HandleFunc("GET /api/v1/server/go/updates/operations/{id}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if uuid.Validate(id) != nil || len(r.URL.Query()) != 0 {
			goUpdateError(w, goupdate.ErrInvalid)
			return
		}
		operation, err := goupdate.GetOperation(id)
		if err != nil {
			goUpdateError(w, err)
			return
		}
		phpJSON(w, http.StatusOK, operation)
	})
}
