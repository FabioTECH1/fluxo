package hostsystem

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	installer "fluxo"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/updatecheck"

	"github.com/google/uuid"
)

func TestPanelReleaseSelection(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		ok       bool
	}{
		{"0.4.70", "0.4.71", true}, {"0.4.71-test.2", "0.4.71", true}, {"0.4.70", "0.4.71-test.1", false},
		{"0.4.72-test.2", "0.4.72-test.3", true}, {"0.4.72-test.3", "0.4.72-test.2", false}, {"0.4.72-test.2", "0.4.73-test.3", false}, {"0.4.72-test.2", "0.4.72-test.3+dev", false}, {"0.4.72-rc.2", "0.4.72-test.3", false},
		{"0.4.71", "0.4.71", false}, {"0.4.71", "0.4.70", false}, {"dev", "0.4.71", false}, {"0.4.71", "1.0.0+build", false},
		{"0.4.70", "0.4.71/../../other", false}, {"0.4.70", "v0.4.71", false}, {"0.4.70", "1.0", false},
	} {
		if updatecheck.AllowsUpgrade(tc.from, tc.to) != tc.ok {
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

func TestPublishedTestInstaller(t *testing.T) {
	script := []byte("test installer")
	release := fmt.Sprintf(`{"tag_name":"v0.4.72-test.3","immutable":true,"prerelease":true,"assets":[{"name":"install.sh","digest":"sha256:%x"}]}`, sha256.Sum256(script))
	if err := matchInstaller(strings.NewReader(release), "0.4.72-test.3", script); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{strings.Replace(release, `"prerelease":true`, `"prerelease":false`, 1), strings.Replace(release, "test.3", "test.4", 1), strings.Replace(release, "sha256:", "sha256:0", 1), strings.Replace(release, "true", `true,"draft":true`, 1)} {
		if matchInstaller(strings.NewReader(bad), "0.4.72-test.3", script) == nil {
			t.Fatal("accepted invalid test installer")
		}
	}
}

func TestEmbeddedPanelVerifierChannel(t *testing.T) {
	if _, err := exec.LookPath("dpkg"); err != nil {
		t.Skip("requires dpkg")
	}
	_, body, ok := strings.Cut(installer.Script, "panel_release_allowed() {")
	if !ok {
		t.Fatal("embedded channel check missing")
	}
	body, _, ok = strings.Cut(body, "\n}")
	if !ok {
		t.Fatal("invalid embedded verifier")
	}
	for _, tc := range []struct {
		from, to string
		allow    bool
	}{
		{"0.4.72-test.2", "v0.4.72-test.3", true},
		{"0.4.72-test.9", "v0.4.72-test.10", true},
		{"0.4.72-test.2", "v0.4.72", true},
		{"0.4.71", "v0.4.72", true},
		{"0.4.71", "v0.4.72-test.3", false},
		{"0.4.72-test.2", "v0.4.73-test.3", false},
		{"0.4.72-test.2", "v0.4.72-test.1", false},
		{"0.4.72-test.2", "v0.4.72-test.03", false},
		{"0.4.72-test.2", "v0.4.72-test.3/other", false},
	} {
		cmd := exec.Command("/bin/bash", "-eu", "-c", "panel_release_allowed() {"+body+"\n}\npanel_release_allowed \"$1\" \"$2\"", "bash", tc.from, tc.to)
		if err := cmd.Run(); (err == nil) != tc.allow {
			t.Errorf("%s -> %s: %v", tc.from, tc.to, err)
		}
	}
}

func TestPanelSchedulerWait(t *testing.T) {
	busy := scheduler.ErrUpgradeGateBusy
	blocked := errors.New("active installer")
	for _, tc := range []struct {
		name                string
		first, second, want error
		calls               int
	}{
		{"resumes", busy, nil, nil, 2}, {"still checks blockers", busy, blocked, blocked, 2},
		{"never retry active installation", blocked, nil, blocked, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, notices := 0, 0
			err := waitForPanelAdmission(context.Background(), func(context.Context) error {
				calls++
				if calls == 1 {
					return tc.first
				}
				return tc.second
			}, func() error { notices++; return nil })
			if err != tc.want || calls != tc.calls || notices != tc.calls-1 {
				t.Fatal(err, calls, notices)
			}
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if err := waitForPanelAdmission(ctx, func(context.Context) error { return busy }, func() error { return nil }); err != errScheduledJobsBusy {
		t.Fatal(err)
	}
}

func TestPanelFailedLogsSurviveRetry(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 5; i++ {
		f, err := os.CreateTemp(dir, "attempt-")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.WriteString(fmt.Sprint(i)); err != nil {
			t.Fatal(err)
		}
		if err = f.Close(); err != nil {
			t.Fatal(err)
		}
		if err = os.Rename(f.Name(), filepath.Join(dir, "last.log")); err != nil {
			t.Fatal(err)
		}
		if i < 4 {
			if err = retainPanelFailure(dir); err != nil {
				t.Fatal(err)
			}
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 4 {
		t.Fatal(files, err)
	}
	for i, name := range []string{"last.log", "failed-1.log", "failed-2.log", "failed-3.log"} {
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil || string(data) != fmt.Sprint(4-i) {
			t.Fatal(name, string(data), err)
		}
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
			t.Fatal(name, err)
		}
	}
}

func TestPanelPackageEvidenceAdmission(t *testing.T) {
	missing := fmt.Errorf("%w: libc6 2.39-0ubuntu8.14", scheduler.ErrUbuntuPackageEvidenceNeeded)
	hard := errors.New("package evidence disagrees with installed manifest")
	if !canQueuePanelAdmission(missing) || canQueuePanelAdmission(hard) || canQueuePanelAdmission(errors.Join(missing, hard)) {
		t.Fatal("only missing evidence may be resolved by the worker")
	}
	for _, tc := range []struct {
		name                string
		initial, prep, next error
		want                error
		calls               string
	}{
		{"nothing to verify", nil, nil, nil, nil, ""},
		{"verify and admit", missing, nil, nil, nil, "prepare,check,"},
		{"recheck finds another blocker", missing, nil, hard, hard, "prepare,check,"},
		{"archive verification fails", missing, hard, nil, hard, "prepare,"},
		{"already refused", hard, nil, nil, hard, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := ""
			err := recheckPanelAdmissionAfterPackageVerification(tc.initial,
				func() error { calls += "check,"; return tc.next },
				func() error { calls += "prepare,"; return tc.prep })
			if err != tc.want || calls != tc.calls {
				t.Fatalf("got error %v and calls %q, want %v and %q", err, calls, tc.want, tc.calls)
			}
		})
	}
	// A terminal verification failure is not a reason to wait for cron.
	err := waitForPanelAdmission(context.Background(), func(context.Context) error { return hard }, func() error {
		t.Fatal("proof failure was presented as waiting for cron")
		return nil
	})
	if err != hard {
		t.Fatalf("worker ignored verification failure: %v", err)
	}
}
