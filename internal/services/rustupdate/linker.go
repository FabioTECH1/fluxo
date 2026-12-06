package rustupdate

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"fluxo/internal/services/laravelrust"
)

var aptInstall = regexp.MustCompile(`^Inst ([a-z0-9][a-z0-9+.:~-]*) \(([a-zA-Z0-9][a-zA-Z0-9+.:~_-]*) `)

func parseLinkerPlan(output string) ([]string, error) {
	var install []string
	for _, line := range strings.Split(output, "\n") {
		if strings.HasPrefix(line, "Remv ") || strings.HasPrefix(line, "Purg ") {
			return nil, errors.New("Rust linker setup would remove an installed package")
		}
		if !strings.HasPrefix(line, "Inst ") {
			continue
		}
		parts := aptInstall.FindStringSubmatch(line)
		if parts == nil {
			return nil, errors.New("Rust linker setup would change an installed package; finish Ubuntu package maintenance first")
		}
		install = append(install, parts[1]+"="+parts[2])
	}
	if len(install) == 0 || len(install) > 100 {
		return nil, errors.New("Rust linker prerequisites could not be resolved from configured Ubuntu packages")
	}
	slices.Sort(install)
	return install, nil
}

func linkerArgs() []string {
	return []string{"-o", "Dpkg::Use-Pty=0", "--no-install-recommends", "--no-upgrade", "--no-remove"}
}

func plannedLinker(ctx context.Context) ([]string, error) {
	if laravelrust.NativeLinkerReady(ctx) == nil {
		return nil, nil
	}
	probeCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	args := append(linkerArgs(), "-s", "install", "gcc", "libc6-dev")
	out, err := runLinkerAPT(probeCtx, args)
	if err != nil {
		return nil, errors.New("Rust linker prerequisites could not be reviewed using the configured Ubuntu packages")
	}
	return parseLinkerPlan(out)
}

func setupLinker(ctx context.Context, expected []string) error {
	if len(expected) == 0 {
		return nil
	}
	// APT's own lock and existing Fluxo installer/lifecycle admission still
	// apply. Re-simulate the exact package selections before executing them.
	simulated, err := runLinkerAPT(ctx, append(append(linkerArgs(), "-s", "install"), expected...))
	if err != nil {
		return err
	}
	actual, err := parseLinkerPlan(simulated)
	if err != nil || !slices.Equal(actual, expected) {
		return errors.New("Rust linker package plan changed; review and retry")
	}
	if _, err := runLinkerAPT(ctx, append(append(linkerArgs(), "-y", "install"), expected...)); err != nil {
		return err
	}
	return laravelrust.NativeLinkerReady(ctx)
}

func runLinkerAPT(ctx context.Context, args []string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/bin/apt-get", args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "DEBIAN_FRONTEND=noninteractive"}
	var writer cappedAPTOutput
	cmd.Stdout, cmd.Stderr = &writer, &writer
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("Ubuntu linker package command failed: %w", err)
	}
	if writer.exceeded {
		return "", errors.New("Ubuntu linker package output exceeded its read limit")
	}
	return writer.content.String(), nil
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
