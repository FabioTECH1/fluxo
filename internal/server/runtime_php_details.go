package server

import (
	"context"
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"fluxo/internal/services/php"
)

var phpDetailBranch = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}$`)

func (s *Server) handlePHPVersionDetails() http.HandlerFunc {
	return phpVersionDetailsHandler(php.InstalledFPMVersions, php.InstalledExtensions)
}

func phpVersionDetailsHandler(inventory func(context.Context) (map[string]php.InstalledFPM, error), extensions func(context.Context, string) ([]string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		branch := r.PathValue("version")
		if !phpDetailBranch.MatchString(branch) || len(r.URL.Query()) != 0 {
			http.Error(w, "Choose a PHP branch such as 8.4", http.StatusBadRequest)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		installed, err := inventory(ctx)
		if err != nil {
			http.Error(w, "Could not read installed PHP packages", http.StatusServiceUnavailable)
			return
		}
		item, found := installed[branch]
		if !found {
			http.Error(w, "This PHP version is not installed", http.StatusNotFound)
			return
		}
		modules, err := extensions(ctx, branch)
		if err != nil {
			http.Error(w, "Could not read PHP extensions", http.StatusServiceUnavailable)
			return
		}
		if modules == nil {
			modules = []string{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(struct {
			Version     string   `json:"version"`
			FullVersion string   `json:"full_version"`
			Extensions  []string `json:"extensions"`
		}{branch, item.FullVersion, modules})
	}
}
