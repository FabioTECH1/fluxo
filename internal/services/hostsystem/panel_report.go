package hostsystem

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"

	installer "fluxo"
	"fluxo/internal/services/updatecheck"
	"fluxo/internal/syscmd"
)

// Only the worker knows if the requested version actually started. A compatible
// installer hands off failure categories, never its output or a second event.
const panelReportEnv = "FLUXO_PANEL_REPORT=1"
const panelReportTimeout = 3 * time.Second

func workerReports(script []byte) bool {
	return bytes.Contains(script, []byte("\n# Fluxo panel reporting protocol: 1\n"))
}

type panelReport struct {
	stage, step, cause, code string
	exit, http               int
	detail                   string
}

func panelStep(stage, step string) panelReport {
	return panelReport{stage: stage, step: step, cause: "unknown", code: "installer_failed", exit: 1}
}

func (r *panelReport) commandFailure(h *Host, script string, err error) {
	var status *exec.ExitError
	if errors.As(err, &status) && status.ExitCode() > 0 {
		r.exit = status.ExitCode()
	}
	if r.exit == 130 || r.exit == 143 {
		r.code = "interrupted"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		r.cause = "operation_timeout"
		if r.stage == "release" {
			r.cause = "timeout"
		}
	}
	// The file is optional and only exists inside this attempt's private stage.
	// The shared reporter validates each field before accepting the classification.
	if b, e := h.read(script + ".failure"); e == nil && len(b) <= 192 {
		r.detail = string(b)
	}
}

func (r panelReport) input(p PanelUpdate) string {
	outcome, installed, httpStatus := "failed", "", ""
	if r.exit == 0 {
		outcome, installed = "success", p.Target
	}
	if r.http >= 400 && r.http <= 599 {
		httpStatus = strconv.Itoa(r.http)
	}
	args := []string{"existing", "upgrade", outcome, p.From, p.Target, installed, r.stage, r.code, strconv.Itoa(r.exit), r.step, r.cause, "", httpStatus}
	data, _ := json.Marshal([]any{args, r.detail})
	return string(data)
}

// Only official production attempts use the collector. Never let an unavailable
// reporter affect the operation or inherit the maintenance lock or app data.
func (h *Host) reportPanel(p PanelUpdate, r panelReport) {
	if h.Root != "" || os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" ||
		os.Getenv("FLUXO_DATA_DIR") != "/var/lib/fluxo" || !updatecheck.AllowsUpgrade(p.From, p.Target) {
		return
	}
	for _, key := range []string{"CI", "GITHUB_ACTIONS", "FLUXO_BASE_RELEASE_ACCEPTANCE", "FLUXO_PHP_UPDATE_VM_TEST", "FLUXO_NODE_UPDATE_VM_TEST", "FLUXO_BINARY_URL"} {
		if os.Getenv(key) != "" {
			return
		}
	}
	if repo := os.Getenv("FLUXO_GITHUB_REPO"); repo != "" && repo != "FabioTECH1/fluxo" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), panelReportTimeout)
	defer cancel()
	_ = syscmd.RunMaintenance(ctx, r.input(p), io.Discard, nil, "/usr/bin/python3", "-I", "-c", installer.Reporter, "--panel")
}
