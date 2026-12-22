package server

import (
	"context"
	"net/http"
	"strings"
	"time"
)

const panelUpdatePath = "/api/v1/panel-update"

func (s *Server) panelUpdate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if err := s.systemMutationScope(); err != nil {
		systemError(w, err)
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		p, e := s.hostSystem.PanelStatus(r.Context())
		if e != nil {
			http.Error(w, "Cannot read Fluxo update status", 503)
			return
		}
		phpJSON(w, 200, p)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", 405)
		return
	}
	if !strings.HasPrefix(sameOriginPanelRequest(r), "https://") {
		http.Error(w, "Use the HTTPS dashboard to update Fluxo", 403)
		return
	}
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		http.Error(w, "Content-Type must be application/json", 415)
		return
	}
	var req struct {
		Target   string `json:"target"`
		Password string `json:"password"`
	}
	if !decodePHPRequest(w, r, &req) {
		return
	}
	if req.Password == "" || len(req.Password) > 1024 || req.Target == "" || len(req.Target) > 64 {
		http.Error(w, "Enter the release version and your current password", 400)
		return
	}
	identity, e := tinkerIdentity(r)
	if e != nil {
		http.Error(w, "Please sign in again", 401)
		return
	}
	if !s.tinker.attempt("panel-update:"+identity.username, "panel-update-ip:"+getClientIP(r)) {
		http.Error(w, "Too many attempts. Try again in 15 minutes", 429)
		return
	}
	if !verifyPassword(req.Password, identity.credential) || !identity.valid() {
		http.Error(w, "Check your current password and try again", 403)
		return
	}
	req.Password = ""
	s.databaseExports.Lock()
	for _, job := range s.databaseExports.jobs {
		if job.Status == "preparing" {
			s.databaseExports.Unlock()
			http.Error(w, "Wait for the database export to finish", 409)
			return
		}
	}
	s.databaseExports.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 18*time.Second)
	defer cancel()
	p, e := s.hostSystem.SchedulePanel(ctx, Version, req.Target)
	if e != nil && p.ID == "" {
		systemError(w, e)
		return
	}
	LogActivityWithUser(0, "panel_update", "Requested Fluxo v"+p.Target, identity.username, getClientIP(r))
	if e != nil {
		p.Phase = "launch_unconfirmed"
	}
	phpJSON(w, 202, p)
}

// A panel request cannot race an in-flight write. After handoff the persisted
// operation also guards a replacement daemon that has just started.
func (s *Server) panelUpdateGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" || r.Method == "HEAD" || !strings.HasPrefix(r.URL.Path, "/api/v1/") || r.URL.Path == "/api/v1/auth/login" || s.systemMutationScope() != nil {
			next.ServeHTTP(w, r)
			return
		}
		if r.URL.Path == panelUpdatePath {
			if !s.panelGate.TryLock() {
				http.Error(w, "Another change is in progress. Try again shortly", 409)
				return
			}
			defer s.panelGate.Unlock()
		} else {
			if !s.panelGate.TryRLock() {
				http.Error(w, "Fluxo update in progress", 409)
				return
			}
			defer s.panelGate.RUnlock()
			p, err := s.hostSystem.PanelStatus(r.Context())
			if err != nil || p.Active() {
				http.Error(w, "Check the Fluxo update status before making changes", 409)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
