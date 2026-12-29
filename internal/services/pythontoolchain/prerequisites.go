package pythontoolchain

import (
	"context"
	"fluxo/internal/installdiag"
	"fmt"
	"strings"
	"time"

	"fluxo/internal/syscmd"
)

var prerequisitePackages = []string{"python3", "python3-venv", "python3-dev", "build-essential", "pkg-config", "ca-certificates"}

func inspectPrerequisites(ctx context.Context) (string, error) {
	return syscmd.Run(ctx, 30*time.Second, "/usr/bin/dpkg-query", "-W", "-f=${binary:Package}\\t${db:Status-Abbrev}\\n")
}

func missingPrerequisites(output string) []string {
	installed := make(map[string]bool)
	for _, line := range strings.Split(output, "\n") {
		name, state, ok := strings.Cut(line, "\t")
		if ok && strings.TrimSpace(state) == "ii" {
			name, _, _ = strings.Cut(name, ":")
			installed[name] = true
		}
	}
	var missing []string
	for _, name := range prerequisitePackages {
		if !installed[name] {
			missing = append(missing, name)
		}
	}
	return missing
}

func ensurePrerequisites(ctx context.Context, inspect func(context.Context) (string, error), run func(context.Context, time.Duration, ...string) (string, error)) error {
	check := func() ([]string, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		output, err := inspect(ctx)
		if err != nil {
			return nil, fmt.Errorf("check installed Python prerequisites: %w", err)
		}
		if strings.TrimSpace(output) == "" {
			return nil, fmt.Errorf("installed package information is empty; Python prerequisites were left unchanged")
		}
		return missingPrerequisites(output), nil
	}
	missing, err := check()
	if err != nil || len(missing) == 0 {
		return err
	}
	if _, err := run(ctx, 5*time.Minute, "update"); err != nil {
		return installdiag.At(fmt.Errorf("update package metadata: %w", err), "", "apt_indexes_failed")
	}
	// An operator may have installed the missing components during the refresh.
	missing, err = check()
	if err != nil || len(missing) == 0 {
		return err
	}
	args := append([]string{"install", "-y", "--no-install-recommends", "--no-upgrade"}, missing...)
	if _, err := run(ctx, 10*time.Minute, args...); err != nil {
		return installdiag.At(fmt.Errorf("install missing Python prerequisites: %w", err), "", "apt_install_failed")
	}
	return nil
}
