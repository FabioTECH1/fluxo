package nginx

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"fluxo/internal/syscmd"
)

var ErrNotStartable = errors.New("Nginx is no longer stopped or failed. Check its status and try again")

// ServiceStatus only offers actions for settled states of the loaded unit.
func ServiceStatus(ctx context.Context) string {
	raw, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/systemctl", "show", "nginx.service", "--property=LoadState,ActiveState,SubState,Job")
	if err != nil {
		return "unknown"
	}
	return serviceStatus(raw)
}

func serviceStatus(raw string) string {
	values := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(raw), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if _, seen := values[key]; !ok || seen {
			return "unknown"
		}
		values[key] = value
	}
	if values["LoadState"] != "loaded" {
		return "unknown"
	}
	if job, ok := values["Job"]; !ok {
		return "unknown"
	} else if job != "" {
		return "busy"
	}
	switch values["ActiveState"] + "/" + values["SubState"] {
	case "active/running":
		return "running"
	case "inactive/dead":
		return "stopped"
	case "failed/failed":
		return "failed"
	}
	return "unknown"
}

func checkStartable(ctx context.Context) error {
	switch ServiceStatus(ctx) {
	case "stopped", "failed":
		return nil
	default:
		return ErrNotStartable
	}
}

// Start is an explicit operator action. Never turn an ordinary reload into a start.
func Start(ctx context.Context) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	if err := checkStartable(ctx); err != nil {
		return err
	}
	if err := migrateTrafficOnStartup(ctx, productionTrafficEnvironment()); err != nil {
		return fmt.Errorf("prepare traffic configuration: %w", err)
	}
	return applyDefaultServer(ctx, func(ctx context.Context) error {
		if err := checkStartable(ctx); err != nil {
			return err
		}
		if _, err := syscmd.Run(ctx, 30*time.Second, "/usr/bin/systemctl", "--job-mode=fail", "start", "nginx.service"); err != nil {
			return err
		}
		if ServiceStatus(ctx) != "running" {
			return errors.New("could not confirm that Nginx is running. Check the service status")
		}
		return nil
	})
}
