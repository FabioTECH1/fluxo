package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
)

func TestGoManagedControlsRefuseChangedWorkerAndSSRBeforeServiceCommands(t *testing.T) {
	oldDB := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	oldQueue, oldSSR := checkGoDaemonRole, checkGoSSRDaemonRole
	t.Cleanup(func() {
		database.DB.Close()
		database.DB = oldDB
		checkGoDaemonRole = oldQueue
		checkGoSSRDaemonRole = oldSSR
	})
	bin := t.TempDir()
	marker := filepath.Join(bin, "unexpected-service-call")
	if err := os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nprintf call >> '"+marker+"'\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	if _, err := database.DB.Exec(`INSERT INTO sites(id,domain,path,app_type,app_port) VALUES(1,'go.test','/home/fluxo/go.test','laravel-go',8080);INSERT INTO daemons(id,site_id,managed_kind,command,directory,status) VALUES(71,1,'laravel_go_queue','owned queue','/home/fluxo/go.test','active'),(72,1,'laravel_go_ssr','owned SSR','/home/fluxo/go.test','active'),(73,1,'laravel_go_app','owned app','/home/fluxo/go.test','active');`); err != nil {
		t.Fatal(err)
	}
	checked := 0
	refuse := func(context.Context, int, int, string) error {
		checked++
		return errors.New("saved application configuration changed; restart the application")
	}
	checkGoDaemonRole, checkGoSSRDaemonRole = refuse, refuse
	s := &Server{}
	for _, row := range []struct{ kind, id string }{{laravelgo.QueueKind, "71"}, {laravelgo.AppKind, "73"}, {laravelgo.SSRKind, "72"}} {
		for _, action := range []string{"start", "restart", "stop"} {
			if row.kind != laravelgo.SSRKind && action == "stop" {
				continue
			}
			for _, site := range []string{"", "1"} {
				r := httptest.NewRequest("POST", "/api/v1/daemons/"+row.id+"/"+action, nil)
				r.SetPathValue("id", site)
				r.SetPathValue("daemon_id", row.id)
				w := httptest.NewRecorder()
				var handler http.HandlerFunc
				switch action {
				case "start":
					handler = s.handleStartDaemon()
				case "restart":
					handler = s.handleRestartDaemon()
				case "stop":
					handler = s.handleStopDaemon()
				}
				handler(w, r)
				if w.Code != http.StatusConflict {
					t.Fatalf("%s %s: %d %s", row.kind, action, w.Code, w.Body)
				}
			}
		}
	}
	if checked != 14 {
		t.Fatalf("not all controls checked ownership: %d", checked)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("refused control reached a service command")
	}
	r := httptest.NewRequest("POST", "/api/v1/daemons/71/stop", nil)
	r.SetPathValue("daemon_id", "71")
	w := httptest.NewRecorder()
	release, ok := s.admitDaemonControl(w, r, 71)
	if !ok {
		t.Fatalf("stale worker could not be stopped: %d %s", w.Code, w.Body)
	}
	release()
	if checked != 14 {
		t.Fatal("stop tried to adopt the new queue settings")
	}
	if _, _, err := siteTeardownProcesses(t.Context(), 1, 0); err == nil {
		t.Fatal("site teardown ignored changed SSR ownership")
	}
}
