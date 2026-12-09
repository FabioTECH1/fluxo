package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"fluxo/internal/services/notifications"
)

func (s *Server) notificationRoutes() {
	s.mux.HandleFunc("GET /api/v1/settings/notifications", s.handleNotificationSettings)
	s.mux.HandleFunc("PUT /api/v1/settings/notifications/{channel}", s.handleNotificationChannel)
	s.mux.HandleFunc("POST /api/v1/settings/notifications/{channel}/test", s.handleNotificationTest)
}

func (s *Server) handleNotificationSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	settings, err := s.notifications.Settings(r.Context())
	if err != nil {
		http.Error(w, "Could not load notification settings.", http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func readNotificationSettings(w http.ResponseWriter, r *http.Request, target any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var trailing any
	if err := decoder.Decode(target); err != nil || decoder.Decode(&trailing) != io.EOF {
		http.Error(w, "Check the notification settings and try again.", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) handleNotificationChannel(w http.ResponseWriter, r *http.Request) {
	channel := notifications.Channel(r.PathValue("channel"))
	if !notifications.ValidChannel(channel) {
		http.NotFound(w, r)
		return
	}
	var request *notifications.ChannelUpdate
	if !readNotificationSettings(w, r, &request) {
		return
	}
	if request == nil {
		http.Error(w, "Enter the channel settings.", http.StatusBadRequest)
		return
	}
	saved, err := s.notifications.SaveChannel(r.Context(), channel, *request, sameOriginPanelRequest(r))
	if err != nil {
		writeNotificationError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, saved)
}

func writeNotificationError(w http.ResponseWriter, err error) {
	if errors.Is(err, notifications.ErrConflict) {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	var invalid notifications.ValidationError
	if errors.As(err, &invalid) {
		http.Error(w, invalid.Error(), http.StatusBadRequest)
		return
	}
	http.Error(w, "Could not save the notification settings. Try again.", http.StatusInternalServerError)
}

func (s *Server) handleNotificationTest(w http.ResponseWriter, r *http.Request) {
	channel := notifications.Channel(r.PathValue("channel"))
	if !notifications.ValidChannel(channel) {
		http.NotFound(w, r)
		return
	}
	if !s.notificationTestMu.TryLock() {
		http.Error(w, "A test is already sending. Try again in a moment.", http.StatusTooManyRequests)
		return
	}
	defer s.notificationTestMu.Unlock()
	if err := s.notifications.SendTest(r.Context(), channel); err != nil {
		status := http.StatusBadGateway
		if errors.Is(err, notifications.ErrChannelNotConfigured) {
			status = http.StatusConflict
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
