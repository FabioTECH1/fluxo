package scheduler

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"fluxo/internal/syscmd"
)

type InstallerInventory struct {
	Action     string             `json:"action"`
	Message    string             `json:"message,omitempty"`
	Packages   map[string]string  `json:"packages"`
	AllowedNew []string           `json:"allowed_new"`
	Backend    BackendObservation `json:"backend"`
}

func InstallerPolicy(ctx context.Context, existing bool) InstallerInventory {
	r := InstallerInventory{Action: "blocked", Packages: map[string]string{}, AllowedNew: []string{}, Backend: observeBackend(ctx)}
	out, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/dpkg-query", "-W", "-f=${binary:Package}\t${db:Status-Status}\t${db:Status-Eflag}\t${Version}\t${Provides}\n")
	if err != nil {
		r.Message = "Unable to inspect installed scheduling providers."
		return r
	}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			continue
		}
		name := strings.SplitN(f[0], ":", 2)[0]
		provider := name == "cron" || name == "cronie" || name == "cron-daemon-common" || name == "systemd-cron" || name == "bcron" || name == "fcron"
		// Versioned virtual Provides are accepted as provider declarations.
		provider = provider || regexp.MustCompile(`(^|,)\s*cron-daemon(?:\s|,|$)`).MatchString(f[4])
		if !provider {
			continue
		}
		if f[1] != "installed" && f[1] != "config-files" && f[1] != "not-installed" || f[2] != "ok" {
			r.Message = "Scheduling packages need repair before installing Fluxo; review their dpkg state."
			return r
		}
		if f[1] == "installed" && f[3] != "" {
			r.Packages[name] = f[3]
		}
	}
	if r.Backend.State == "unknown" || r.Backend.State == "ambiguous" {
		r.Message = r.Backend.Message
		return r
	}
	// A panel upgrade is not authorization to install/activate a missing engine.
	if existing {
		r.Action = "preserve"
		return r
	}
	providers := len(r.Packages)
	if _, ok := r.Packages["cron-daemon-common"]; ok {
		providers--
	}
	if providers > 0 || r.Backend.State != "missing" {
		r.Action = "preserve"
		return r
	}
	if hasExistingSchedules() {
		r.Message = "No scheduling engine is installed, but existing cron files could become active. Configure the intended scheduler before installing Fluxo; no schedules were started."
		return r
	}
	r.Action = "install-cron"
	r.AllowedNew = []string{"cron", "cron-daemon-common"}
	return r
}

// A stock Ubuntu 24.04 Minimal image ships these maintenance jobs without
// a scheduler. Only the exact reviewed contents in their protected locations
// may become active. Any local edit or unfamiliar package revision needs review.
var ubuntuMaintenanceJobs = map[string]string{
	"/etc/cron.d/e2scrub_all":    "d4df081b982b23e66cac7102f9d91032f296caf13031991d90af44ee6cbf6e3b",
	"/etc/cron.daily/apt-compat": "1983c659b042b1ec26127e7874954d83cd97eb8dcfd03238a7d2031ea0182fbe",
	"/etc/cron.daily/apport":     "ece406240beddfd8d262a9f0f2ffd5aa40cae4bf5401e7641db3ae1aca737a39",
	"/etc/cron.daily/dpkg":       "9f2fdd4b4e7706dda74e8e443e1e1da0fbbb19c62a58e230e90d648b69177c35",
}

func stockInstallerSchedule(path string) bool {
	want, known := ubuntuMaintenanceJobs[path]
	if !known || trustedFile(path) != nil {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() > 64<<10 {
		return false
	}
	data, err := os.ReadFile(path)
	return err == nil && hashBytes(data) == want
}

func hasExistingSchedules() bool {
	return existingSchedulesAt("/")
}

func existingSchedulesAt(root string) bool {
	resolve := func(path string) string { return filepath.Join(root, strings.TrimPrefix(path, "/")) }
	for _, dir := range []string{"/etc/cron.hourly", "/etc/cron.daily", "/etc/cron.weekly", "/etc/cron.monthly"} {
		dir = resolve(dir)
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return true
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			path := filepath.Join(dir, entry.Name())
			st, err := os.Lstat(path)
			if err != nil || st.Mode()&os.ModeSymlink != 0 {
				return true
			}
			if st.Mode().IsRegular() && st.Mode().Perm()&0111 != 0 && !stockInstallerSchedule(path) {
				return true
			}
		}
	}
	paths := []string{resolve("/etc/crontab"), resolve("/etc/anacrontab")}
	for _, dir := range []string{"/etc/cron.d", "/var/spool/cron/crontabs"} {
		dir = resolve(dir)
		entries, err := os.ReadDir(dir)
		if err != nil && !os.IsNotExist(err) {
			return true
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), ".") {
				paths = append(paths, filepath.Join(dir, entry.Name()))
			}
		}
	}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return true
		}
		if stockInstallerSchedule(path) {
			continue
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return true
		}
		for _, line := range strings.Split(string(b), "\n") {
			line = strings.TrimSpace(line)
			if line != "" && !strings.HasPrefix(line, "#") {
				return true
			}
		}
	}
	return false
}
