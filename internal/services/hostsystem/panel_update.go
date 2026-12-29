package hostsystem

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	installer "fluxo"
	"fluxo/internal/installdiag"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/updatecheck"
	"fluxo/internal/syscmd"
	"github.com/google/uuid"
)

const panelDir = "/var/lib/fluxo-panel-update"
const panelState = panelDir + "/state.json"
const panelUnit = "fluxo-panel-update.service"

type PanelUpdate struct {
	ID            string    `json:"id,omitempty"`
	From          string    `json:"from,omitempty"`
	Target        string    `json:"target,omitempty"`
	Phase         string    `json:"phase"`
	SchedulerWait bool      `json:"scheduler_wait,omitempty"`
	Started       time.Time `json:"started_at,omitzero"`
}

func (p PanelUpdate) Active() bool {
	return p.Phase == "queued" || p.Phase == "verifying" || p.Phase == "installing"
}

func (h *Host) savePanel(p PanelUpdate) error {
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	return h.write(panelState, b, 0600)
}
func (h *Host) readPanel() (PanelUpdate, error) {
	b, e := h.read(panelState)
	if os.IsNotExist(e) {
		return PanelUpdate{Phase: "idle"}, nil
	}
	var p PanelUpdate
	if e != nil {
		return p, e
	}
	if json.Unmarshal(b, &p) != nil || !updatecheck.AllowsUpgrade(p.From, p.Target) || p.Started.IsZero() {
		return p, errors.New("Invalid panel update record")
	}
	switch p.Phase {
	case "queued", "verifying", "installing", "incompatible", "interrupted", "blocked", "installation_failed", "verification_failed", "completed":
	default:
		return p, errors.New("Invalid panel update phase")
	}
	if _, e = uuid.Parse(p.ID); e != nil {
		return p, e
	}
	return p, nil
}

// A killed worker cannot mark itself failed. Never infer success from a new
// binary alone or replay a transaction after a reboot.
func (h *Host) PanelStatus(ctx context.Context) (PanelUpdate, error) {
	p, e := h.readPanel()
	if e != nil || !p.Active() {
		return p, e
	}
	raw, e := h.Run(ctx, "/usr/bin/systemctl", "show", panelUnit, "--property=ActiveState", "--value")
	if e != nil {
		return p, e
	}
	switch strings.TrimSpace(raw) {
	case "active", "activating", "deactivating", "reloading":
		return p, nil
	case "inactive", "failed":
		if p.Phase == "queued" && time.Since(p.Started) < time.Minute {
			return p, nil
		}
		// Fence the ticket before admitting writes, including a delayed launch.
		lockCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		release, err := h.Gate(lockCtx)
		if err != nil {
			return p, err
		}
		defer release()
		latest, e := h.readPanel()
		if e != nil || latest != p {
			return latest, e
		}
		p.Phase = "interrupted"
		return p, h.savePanel(p)
	default:
		return p, errors.New("Cannot confirm update service status")
	}
}

// The manifest is useful for discovery, but can lag a promotion.
func verifyPublishedInstaller(ctx context.Context, target string, script []byte, r *panelReport) error {
	endpoint := "https://api.github.com/repos/FabioTECH1/fluxo/releases/"
	path := "latest"
	if updatecheck.IsTestVersion(target) {
		path = "tags/v" + target
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+path, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		_, r.cause, _ = installdiag.Classify(err, "", "download_failed")
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if res.StatusCode >= 400 && res.StatusCode <= 599 {
			r.http = res.StatusCode
			r.cause = "http_error"
		}
		return errors.New("Cannot confirm the latest release")
	}
	return matchInstaller(io.LimitReader(res.Body, 2<<20), target, script)
}

func matchInstaller(r io.Reader, target string, script []byte) error {
	var release struct {
		Tag                          string `json:"tag_name"`
		Immutable, Draft, Prerelease bool
		Assets                       []struct{ Name, Digest string }
	}
	if json.NewDecoder(r).Decode(&release) == nil && release.Immutable && !release.Draft && release.Prerelease == updatecheck.IsTestVersion(target) && release.Tag == "v"+target {
		for _, a := range release.Assets {
			if a.Name == "install.sh" && a.Digest == fmt.Sprintf("sha256:%x", sha256.Sum256(script)) {
				return nil
			}
		}
	}
	return errors.New("Cannot confirm the published installer")
}

func checkOffer(ctx context.Context, from, to string) error {
	if !updatecheck.AllowsUpgrade(from, to) {
		return errors.New("Choose a newer Fluxo release from your update channel")
	}
	offer := updatecheck.NewBase(from).Status(ctx)
	if !offer.UpdateAvailable || offer.LatestVersion != to {
		return errors.New("Could not confirm the latest release. Refresh and try again")
	}
	return nil
}

// The result becomes visible before the worker finishes bounded delivery.
// Give an immediate retry time to reuse the unit name before creating a ticket.
// Never wait with the maintenance gate or package locks held.
func (h *Host) waitPanelExit(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, panelReportTimeout+time.Second)
	defer cancel()
	for {
		state, err := h.Run(ctx, "/usr/bin/systemctl", "show", panelUnit, "--property=ActiveState", "--value")
		if err != nil {
			return errors.New("Cannot confirm update service status")
		}
		switch strings.TrimSpace(state) {
		case "inactive", "failed":
			return nil
		case "active", "activating", "deactivating", "reloading":
			if h.pause(ctx, 200*time.Millisecond) != nil {
				return errors.New("The previous Fluxo update is finishing. Try again shortly")
			}
		default:
			return errors.New("Cannot confirm update service status")
		}
	}
}

func (h *Host) SchedulePanel(ctx context.Context, from, to string) (PanelUpdate, error) {
	var p PanelUpdate
	if prior, err := h.PanelStatus(ctx); err != nil {
		return p, err
	} else if prior.Active() {
		return p, errors.New("A Fluxo update is already running")
	} else if prior.ID != "" {
		if err := h.waitPanelExit(ctx); err != nil {
			return p, err
		}
	}
	if err := checkOffer(ctx, from, to); err != nil {
		return p, err
	}
	unlock, err := h.Gate(ctx)
	if err != nil {
		return p, err
	}
	defer unlock()
	if err = sameInstalledImage(); err != nil {
		return p, err
	}
	if err = h.directory("/var/lib"); err != nil {
		return p, err
	}
	if err = os.Mkdir(panelDir, 0700); err != nil && !os.IsExist(err) {
		return p, err
	}
	if err = h.directory(panelDir); err != nil {
		return p, err
	}
	old, err := h.readPanel()
	if err != nil {
		return p, err
	}
	if old.Active() {
		return p, errors.New("A Fluxo update is already running")
	}
	releaseWork, err := packages.PanelWork(ctx, false)
	if err != nil {
		return p, errors.New("Wait for backups to finish before updating")
	}
	defer releaseWork()
	// Only the independent worker may wait. It repeats every admission
	// check before installation, including checks after the scheduler gate.
	if err = h.panelAdmission(ctx, false); err != nil && !canQueuePanelAdmission(err) {
		return p, err
	}
	p = PanelUpdate{ID: uuid.NewString(), From: from, Target: to, Phase: "queued", Started: time.Now().UTC()}
	if err = h.savePanel(p); err != nil {
		return PanelUpdate{}, err
	}
	// Keep the durable ID even on a lost acknowledgement. The worker cannot
	// enter the gate until this request releases it.
	_, err = h.Run(ctx, "/usr/bin/systemd-run", "--unit="+panelUnit, "--collect", "--property=Type=exec", "--property=Restart=no", "--property=TimeoutStopSec=infinity", "--setenv=FLUXO_ENV=prod", "--setenv=FLUXO_DATA_DIR=/var/lib/fluxo", "/usr/local/bin/fluxo", "panel-update-worker", p.ID)
	return p, err
}

func (h *Host) panelAdmission(ctx context.Context, prepareEvidence bool) error {
	reboot, e := h.RebootState()
	if e != nil {
		return e
	}
	if reboot != nil && reboot.Phase != "failed" {
		boot, e := h.BootID()
		if e != nil || boot == reboot.BootID {
			return errors.New("Check the pending server restart first")
		}
	}
	if _, e = h.read("/var/lib/fluxo-installer/preferences.json"); e != nil {
		return errors.New("Installer choices are unavailable. Update through SSH first")
	}
	if !prepareEvidence {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}
	release, err := admission(ctx, prepareEvidence)
	if err != nil {
		return err
	}
	release()
	return nil
}

// A missing receipt can only be prepared by the worker, after it has
// authenticated the target installer. All installation checks still run.
func canQueuePanelAdmission(err error) bool {
	return temporarySchedulerWait(err) || scheduler.UbuntuPackageEvidencePending(err)
}

func temporarySchedulerWait(err error) bool {
	return err == scheduler.ErrUpgradeGateBusy || scheduler.InstallerCronDrainPending(err) || maintenancetask.InstallerTaskDrainPending(err)
}

var errScheduledJobsBusy = errors.New("Scheduled jobs are still running. Try updating Fluxo again in a minute")

func waitForPanelAdmission(ctx context.Context, check func(context.Context) error, waiting func() error) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	notified := false
	for {
		err := check(ctx)
		if err == nil {
			return ctx.Err()
		}
		if !temporarySchedulerWait(err) {
			return err
		}
		if !notified {
			if err := waiting(); err != nil {
				return err
			}
			notified = true
		}
		select {
		case <-ctx.Done():
			if ctx.Err() == context.DeadlineExceeded {
				return errScheduledJobsBusy
			}
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// Keep the three most recent failed attempts even when the next run succeeds.
// The worker owns the gate and last.log is a newly created private file.
func retainPanelFailure(dir string) error {
	for i := 3; i > 1; i-- {
		err := os.Rename(filepath.Join(dir, fmt.Sprintf("failed-%d.log", i-1)), filepath.Join(dir, fmt.Sprintf("failed-%d.log", i)))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.Link(filepath.Join(dir, "last.log"), filepath.Join(dir, "failed-1.log"))
}

func ExecutePanelUpdate(id, version string) error {
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" || os.Getenv("FLUXO_DATA_DIR") != "/var/lib/fluxo" {
		return errors.New("Installed service required")
	}
	h := New()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	unlock, e := h.Gate(ctx)
	if e != nil {
		return e
	}
	// Only a validated worker ticket can produce a result. Release the gate
	// before delivery. Checks, rejected requests and status polling stay local.
	var r panelReport
	var p PanelUpdate
	defer func() {
		if r.stage != "" {
			h.reportPanel(p, r)
		}
	}()
	defer unlock()
	p, e = h.readPanel()
	if e != nil {
		return e
	}
	if p.ID != id || p.From != version || p.Phase != "queued" || time.Since(p.Started) > time.Minute || time.Since(p.Started) < 0 {
		return errors.New("Stale panel update request")
	}
	r = panelStep("preflight", "host_preflight")
	return h.runPanel(p, &r)
}

func (h *Host) runPanel(p PanelUpdate, r *panelReport) (err error) {
	failed := "verification_failed"
	defer func() {
		if err != nil {
			p.Phase = failed
			err = errors.Join(err, h.savePanel(p))
		}
	}()
	if err = sameInstalledImage(); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(panelDir, "stage-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	verifier := filepath.Join(dir, "verify.sh")
	if err = os.WriteFile(verifier, []byte(installer.Script), 0600); err != nil {
		return err
	}
	// Installer output may contain sensitive data. Never expose it to a browser
	// or the system journal. Only root can read the current and retained logs.
	log, err := os.CreateTemp(panelDir, "log-")
	if err != nil {
		return err
	}
	defer log.Close()
	if _, err = fmt.Fprintln(log, "Panel update", p.ID); err != nil {
		return err
	}
	if err = os.Rename(log.Name(), panelDir+"/last.log"); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			fmt.Fprintf(log, "\nPanel update %s: %v\n", failed, err)
			err = errors.Join(err, retainPanelFailure(panelDir))
		}
	}()
	p.Phase = "verifying"
	if err = h.savePanel(p); err != nil {
		return err
	}
	env := []string{"FLUXO_VERSION=v" + p.Target, "DEBIAN_FRONTEND=noninteractive"}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	*r = panelStep("release", "release_download")
	if err = syscmd.RunMaintenance(ctx, "", log, append(env, panelReportEnv, "FLUXO_PANEL_VERIFY_ONLY=1", "FLUXO_PANEL_FROM="+p.From, "FLUXO_PANEL_STAGE="+dir), "/bin/bash", verifier); err != nil {
		r.commandFailure(h, verifier, err)
		return fmt.Errorf("verify installer: %w", err)
	}
	// Only the embedded verifier publishes this path, by atomic rename.
	*r = panelStep("release", "release_provenance")
	script := filepath.Join(dir, "install.sh")
	st, e := os.Lstat(script)
	if e != nil || !st.Mode().IsRegular() || st.Size() == 0 {
		return errors.New("Verified installer missing")
	}
	data, err := os.ReadFile(script)
	if err != nil {
		return err
	}
	r.cause = "provenance_failed"
	if err = verifyPublishedInstaller(ctx, p.Target, data, r); err != nil {
		return err
	}
	// Protocol 1 guarantees both installer exclusion and a status endpoint.
	if !bytes.Contains(data, []byte("\n# Fluxo panel update protocol: 1\n")) {
		failed = "incompatible"
		*r = panelStep("compatibility", "compatibility")
		r.cause = "compatibility_required"
		return errors.New("This release requires the SSH installer")
	}
	failed = "blocked"
	*r = panelStep("preflight", "host_preflight")
	workCtx, stop := context.WithTimeout(ctx, 5*time.Second)
	defer stop()
	releaseWork, err := packages.PanelWork(workCtx, false)
	if err != nil {
		_, r.cause, _ = installdiag.Classify(err, "", "lock_failed")
		return err
	}
	defer releaseWork()
	*r = panelStep("release", "release_download")
	if err = checkOffer(ctx, p.From, p.Target); err != nil {
		_, r.cause, _ = installdiag.Classify(err, "", "offer_failed")
		return err
	}
	*r = panelStep("preflight", "host_preflight")
	err = waitForPanelAdmission(ctx, func(ctx context.Context) error {
		return h.panelAdmission(ctx, true)
	}, func() error {
		p.SchedulerWait = true
		return h.savePanel(p)
	})
	if err != nil {
		p.SchedulerWait = err == errScheduledJobsBusy
		if p.SchedulerWait {
			*r = panelStep("execution", "scheduler_setup")
			r.cause = "scheduler_wait"
		} else if c := scheduler.InstallerFailureCause(err); c != "" {
			*r = panelStep("execution", "scheduler_verify")
			r.cause = c
		} else {
			_, r.cause, _ = installdiag.Classify(err, "", "maintenance_check")
		}
		return err
	}
	p.SchedulerWait = false
	// Package verification can take time even when cron was already idle.
	*r = panelStep("release", "release_download")
	if err = checkOffer(ctx, p.From, p.Target); err != nil {
		_, r.cause, _ = installdiag.Classify(err, "", "offer_failed")
		return err
	}
	*r = panelStep("preflight", "host_preflight")
	if err = sameInstalledImage(); err != nil {
		return err
	}
	p.Phase = "installing"
	if err = h.savePanel(p); err != nil {
		return err
	}
	failed = "installation_failed"
	if workerReports(data) {
		env = append(env, panelReportEnv)
	} else {
		// Protocol 1 predates the handoff. Leave that installer's report alone.
		defer func() { r.stage = "" }()
	}
	*r = panelStep("execution", "unknown")
	// No request deadline or browser cancellation may kill dpkg mid-transaction.
	if err = syscmd.RunMaintenance(context.Background(), "", log, env, "/bin/bash", script); err != nil {
		r.commandFailure(h, script, err)
		return fmt.Errorf("installer: %w", err)
	}
	*r = panelStep("finalize", "installation_state")
	if err = h.installedTool("/usr/local/bin/fluxo"); err != nil {
		return err
	}
	got, err := h.Run(context.Background(), "/usr/local/bin/fluxo", "--version")
	if err != nil || strings.TrimSpace(got) != "fluxo version "+p.Target {
		r.cause = "version_check"
		return errors.New("Installed version differs from the reviewed release")
	}
	*r = panelStep("service", "panel_health")
	r.cause = "service_unhealthy"
	running, err := h.Run(context.Background(), "/usr/bin/systemctl", "is-active", "fluxo.service")
	if err != nil || strings.TrimSpace(running) != "active" {
		return errors.New("Dashboard is unavailable")
	}
	p.Phase = "completed"
	*r = panelStep("finalize", "finalize")
	if err = h.savePanel(p); err != nil {
		return err
	}
	*r = panelReport{stage: "complete", step: "finalize", cause: "unknown"}
	return nil
}
