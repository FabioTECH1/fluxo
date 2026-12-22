package hostsystem

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestPanelReleaseSelection(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		ok       bool
	}{
		{"0.4.70", "0.4.71", true}, {"0.4.71-test.2", "0.4.71", true}, {"0.4.70", "0.4.71-test.1", false},
		{"0.4.71", "0.4.71", false}, {"0.4.71", "0.4.70", false}, {"dev", "0.4.71", false}, {"0.4.71", "1.0.0+build", false},
		{"0.4.70", "0.4.71/../../other", false}, {"0.4.70", "v0.4.71", false}, {"0.4.70", "1.0", false},
	} {
		if stableUpgrade(tc.from, tc.to) != tc.ok {
			t.Errorf("unexpected offer %s -> %s", tc.from, tc.to)
		}
	}
}
func TestPanelUpdateSurvivesServiceReplacement(t *testing.T) {
	state := "active"
	h := &Host{Root: t.TempDir(), Run: func(ctx context.Context, cmd string, args ...string) (string, error) {
		if cmd != "/usr/bin/systemctl" || args[0] != "show" || args[1] != panelUnit {
			t.Fatal(cmd, args)
		}
		return state, nil
	}}
	ctx := context.Background()
	if err := os.Chmod(h.Root, 0700); err != nil {
		t.Fatal(err)
	}
	if p, err := h.PanelStatus(ctx); err != nil || p.Phase != "idle" {
		t.Fatal(p, err)
	}
	if err := os.MkdirAll(h.path("/run"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.path(panelDir), 0700); err != nil {
		t.Fatal(err)
	}
	p := PanelUpdate{ID: uuid.NewString(), From: "0.4.70", Target: "0.4.71", Phase: "installing", Started: time.Now().UTC()}
	if err := h.savePanel(p); err != nil {
		t.Fatal(err)
	}
	restarted := &Host{Root: h.Root, Run: h.Run}
	if got, err := restarted.PanelStatus(ctx); err != nil || got != p {
		t.Fatal(got, err)
	}
	if _, err := h.SchedulePanel(ctx, p.From, p.Target); err == nil {
		t.Fatal("allowed duplicate operation")
	}
	state = "inactive"
	if got, err := restarted.PanelStatus(ctx); err != nil || got.Phase != "interrupted" || got.Active() {
		t.Fatal(got, err)
	}
	if got, err := h.readPanel(); err != nil || got.Phase != "interrupted" {
		t.Fatal("lost interruption fence")
	}
	p.Phase = "queued"
	p.Started = time.Now().UTC().Add(-30 * time.Second)
	if err := h.savePanel(p); err != nil {
		t.Fatal(err)
	}
	if got, err := h.PanelStatus(ctx); err != nil || !got.Active() {
		t.Fatal(got, err)
	}
	p.Started = p.Started.Add(-time.Minute)
	if err := h.savePanel(p); err != nil {
		t.Fatal(err)
	}
	if got, err := h.PanelStatus(ctx); err != nil || got.Phase != "interrupted" {
		t.Fatal(got, err)
	}
	if got, err := h.readPanel(); err != nil || got.Active() {
		t.Fatal(got, err)
	}
	p.Phase = "completed"
	if err := h.savePanel(p); err != nil {
		t.Fatal(err)
	}
	if got, err := restarted.PanelStatus(ctx); err != nil || got != p {
		t.Fatal(got, err)
	}
	if err := os.Chmod(h.path(panelState), 0666); err != nil {
		t.Fatal(err)
	}
	if _, err := h.PanelStatus(ctx); err == nil {
		t.Fatal("trusted unsafe state")
	}
}

func TestPublishedInstaller(t *testing.T) {
	script := []byte("fixture")
	release := fmt.Sprintf(`{"tag_name":"v1.2.3","immutable":true,"assets":[{"name":"install.sh","digest":"sha256:%x"}]}`, sha256.Sum256(script))
	if matchInstaller(strings.NewReader(release), "1.2.3", script) != nil {
		t.Fatal("rejected matching asset")
	}
	if matchInstaller(strings.NewReader(release), "1.2.3", []byte("changed")) == nil {
		t.Fatal("accepted changed installer")
	}
	for _, bad := range []string{"{}", strings.ReplaceAll(release, "true", "false"), strings.ReplaceAll(release, "1.2.3", "1.2.4")} {
		if matchInstaller(strings.NewReader(bad), "1.2.3", script) == nil {
			t.Fatal("accepted unexpected release")
		}
	}
}
