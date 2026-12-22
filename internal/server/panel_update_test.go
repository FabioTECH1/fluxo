package server

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPanelUpdateAdmission(t *testing.T) {
	_, _, pw, token := tinkerFixture(t)
	s := NewServer(nil, t.TempDir(), false)
	s.hostSystem.Root = t.TempDir()
	if err := os.Chmod(s.hostSystem.Root, 0700); err != nil {
		t.Fatal(err)
	}
	body := `{"target":"0.4.71-test.2","password":"` + pw + `"}`
	head := httptest.NewRequest("HEAD", "https://panel.test"+panelUpdatePath, strings.NewReader(body))
	head.Header.Set("Authorization", "Bearer "+token)
	head.Header.Set("Origin", "https://panel.test")
	head.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, head)
	if recorder.Code != 200 {
		t.Fatal("HEAD attempted mutation", recorder.Code)
	}
	for _, tc := range []struct {
		origin, body, token string
		want                int
	}{
		{"https://panel.test", body, "", 401},
		{"https://other.test", body, token, 403},
		{"https://panel.test", `{"url":"https://example.invalid"}`, token, 400},
		{"https://panel.test", `{"target":"0.4.71","password":"bad"}`, token, 403},
		{"https://panel.test", body, token, 409},
	} {
		r := httptest.NewRequest("POST", "https://panel.test"+panelUpdatePath, strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+tc.token)
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.want || strings.Contains(w.Body.String(), pw) {
			t.Fatalf("expected %d, got %d", tc.want, w.Code)
		}
	}

	s.databaseExports.jobs = map[string]*databaseExport{"active": {Status: "preparing"}}
	exportReq := head.Clone(head.Context())
	exportReq.Method = "POST"
	exportReq.Body = httptest.NewRequest("POST", "/", strings.NewReader(body)).Body
	busy := httptest.NewRecorder()
	s.ServeHTTP(busy, exportReq)
	if busy.Code != 409 || !strings.Contains(busy.Body.String(), "database export") {
		t.Fatalf("did not protect active export: %d %s", busy.Code, busy.Body.String())
	}
}
