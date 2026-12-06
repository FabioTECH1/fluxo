package rustupdate

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
	"fluxo/internal/syscmd"
)

var errPackagePreparation = errors.New("Rust linker setup stopped before native handoff")

//go:embed linker_apt.py
var linkerAPT string

//go:embed linker_provenance.py
var linkerProvenance string

type linkerPackage struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Size    int64  `json:"size"`
}

type linkerPlan struct {
	Packages  []linkerPackage     `json:"packages"`
	Triggers  map[string]string   `json:"triggers"`
	Protected map[string][]string `json:"protected"`
	Sources   map[string]string   `json:"sources"`
	Hooks     map[string]string   `json:"hooks"`
	Starting  map[string][]string `json:"starting"`
}

func (p linkerPlan) display() []string {
	var result []string
	for _, item := range p.Packages {
		result = append(result, item.ID+"="+item.Version)
	}
	return result
}

func plannedLinker(ctx context.Context) (linkerPlan, error) {
	if laravelrust.NativeLinkerReady(ctx) == nil {
		return linkerPlan{}, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return runLinkerAPT(probeCtx, "inspect", linkerPlan{})
}

func setupLinker(ctx context.Context, plan linkerPlan) error {
	if len(plan.Packages) == 0 {
		return laravelrust.NativeLinkerReady(ctx)
	}
	if _, err := runLinkerAPT(ctx, "apply", plan); err != nil {
		return err
	}
	verified, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return laravelrust.NativeLinkerReady(verified)
}

func sameLinkerPlan(a, b linkerPlan) bool { return reflect.DeepEqual(a, b) }

func linkerCommandContext(ctx context.Context, action string) (context.Context, time.Duration, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	budget := 3 * time.Minute
	if end, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(end))
	}
	if action == "apply" {
		// Python bounds acquisition and pre-dpkg verification separately.
		// Keep this synchronous child and the host lease until dpkg finishes,
		// even if the deadline expires after the native handoff.
		ctx = context.WithoutCancel(ctx)
	}
	return ctx, budget, nil
}

func runLinkerAPT(ctx context.Context, action string, plan linkerPlan) (linkerPlan, error) {
	commandCtx, budget, err := linkerCommandContext(ctx, action)
	if err != nil {
		if action == "apply" {
			err = errors.Join(errPackagePreparation, err)
		}
		return linkerPlan{}, err
	}
	var cancellation string
	if action == "apply" {
		dir, err := os.MkdirTemp("/var/lib/fluxo", ".rust-apt-stop-")
		if err != nil {
			return linkerPlan{}, errors.Join(errPackagePreparation, err)
		}
		cancellation = filepath.Join(dir, "cancelled")
		done, closed := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(closed)
			select {
			case <-ctx.Done():
				_ = os.WriteFile(cancellation, nil, 0600)
			case <-done:
			}
		}()
		defer func() {
			close(done)
			<-closed
			_ = os.Remove(cancellation)
			_ = os.Remove(dir)
		}()
	}
	body, err := json.Marshal(struct {
		Action  string     `json:"action"`
		Plan    linkerPlan `json:"plan"`
		Seconds float64    `json:"prepare_seconds"`
		Cancel  string     `json:"cancel_file,omitempty"`
	}{Action: action, Plan: plan, Seconds: budget.Seconds(), Cancel: cancellation})
	if err != nil {
		return linkerPlan{}, err
	}
	implementation := packages.APTNativeLock + "\n" + linkerProvenance + "\n" + linkerAPT
	source, err := json.Marshal(implementation)
	if err != nil {
		return linkerPlan{}, err
	}
	// JSON is used as data inside a Python string, not as executable input.
	adapter := "import json\nAPT_GUARD_SOURCE = " + string(source) + "\n" + implementation
	var output cappedAPTOutput
	err = syscmd.RunMaintenance(commandCtx, string(body), &output,
		[]string{"DEBIAN_FRONTEND=noninteractive", "DEBIAN_PRIORITY=critical", "NEEDRESTART_MODE=l", "APT_LISTCHANGES_FRONTEND=none", "SYSTEMD_OFFLINE=1", "UCF_FORCE_CONFFOLD=1"},
		"/usr/bin/python3", "-I", "-c", adapter)
	if output.exceeded {
		return linkerPlan{}, errors.New("Ubuntu linker transaction exceeded its diagnostic limit")
	}
	const marker = "FLUXO_RUST_APT:"
	for _, line := range strings.Split(output.content.String(), "\n") {
		if response, found := strings.CutPrefix(line, marker); found {
			var result struct {
				Plan          linkerPlan `json:"plan"`
				Error         string     `json:"error"`
				BeforeHandoff bool       `json:"before_handoff"`
			}
			if err := json.Unmarshal([]byte(response), &result); err != nil {
				return linkerPlan{}, err
			}
			if result.Error != "" {
				failure := errors.New(result.Error)
				if action == "apply" && result.BeforeHandoff {
					failure = errors.Join(errPackagePreparation, failure)
				}
				return linkerPlan{}, failure
			}
			if err == nil {
				return result.Plan, nil
			}
		}
	}
	if err != nil {
		return linkerPlan{}, fmt.Errorf("Ubuntu linker transaction did not report a reviewed result: %w", err)
	}
	return linkerPlan{}, errors.New("Ubuntu linker transaction did not report a reviewed result")
}

type cappedAPTOutput struct {
	content  strings.Builder
	exceeded bool
}

func (w *cappedAPTOutput) Write(p []byte) (int, error) {
	if w.content.Len()+len(p) > 1<<20 {
		w.exceeded = true
		return len(p), nil
	}
	if !w.exceeded {
		_, _ = w.content.Write(p)
	}
	return len(p), nil
}
