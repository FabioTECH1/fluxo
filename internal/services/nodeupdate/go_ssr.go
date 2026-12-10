package nodeupdate

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/syscmd"
)

func goSSRCommandAt(u Unit, executable nodeExecutable) (string, error) {
	if u.GoSSR == nil || executable.Legacy != nil {
		return "", errors.New("Go SSR requires a Fluxo-managed Node.js release")
	}
	path := filepath.Dir(filepath.Dir(u.Directory))
	if u.Directory != laravelgo.RuntimePath(path) {
		return "", errors.New("Go SSR directory changed during maintenance")
	}
	return laravelgoruntime.GoSSRCommand(path, u.GoSSR.Host, u.Port, executable.Path)
}

// Read the saved role, then admit only the exact launchers that this Node
// generation can select. A stale version pin before review requires a site
// restart to pick up the verified current release.
func readGoSSRUnit(ctx context.Context, u Unit, executables []nodeExecutable) (Unit, []string, error) {
	s, err := laravelgoruntime.InspectGoSSRService(ctx, u.SiteID, u.ID)
	if err != nil {
		return u, nil, err
	}
	u.GoSSR = &GoSSRBinding{Host: s.Host, Release: s.Release}
	u.Command, u.Directory, u.Port = s.Command, s.Directory, s.Port
	var commands []string
	for _, executable := range executables {
		command, err := goSSRCommandAt(u, executable)
		if err != nil {
			return u, nil, err
		}
		commands = append(commands, command)
	}
	if !slices.Contains(commands, u.Command) {
		return u, nil, errors.New("Go SSR is pinned to a Node.js release outside this review")
	}
	return u, commands, nil
}

func inspectGoSSRConsumer(ctx context.Context, u Unit, executables []nodeExecutable, generationID string, original *Impact) (Unit, error) {
	u, commands, err := readGoSSRUnit(ctx, u, executables)
	if err != nil {
		return u, err
	}
	if original != nil {
		for _, saved := range original.Units {
			if sameGoSSRBinding(saved, u) {
				u, err = observeUnitWithSSR(ctx, u, generationID, true, commands)
				if err != nil {
					return u, err
				}
				return inspectConsumerAt(ctx, u, executables, original)
			}
		}
		return u, errors.New("Go SSR service or active release changed since the original update")
	}
	u, err = observeUnit(ctx, u, generationID, false)
	if err != nil {
		return u, err
	}
	return inspectConsumerAt(ctx, u, executables, nil)
}

func sameGoSSRBinding(a, b Unit) bool {
	return a.GoSSR != nil && b.GoSSR != nil && a.ID == b.ID && a.SiteID == b.SiteID &&
		a.Name == b.Name && a.Directory == b.Directory && a.Port == b.Port && *a.GoSSR == *b.GoSSR
}

func matchGoSSRDefinition(u Unit, raw string, alternatives []string) (string, error) {
	if raw == daemon.LaravelServiceDefinition(u.ID, u.Command, u.Directory) {
		return u.Command, nil
	}
	for _, command := range alternatives {
		if raw == daemon.LaravelServiceDefinition(u.ID, command, u.Directory) {
			return command, nil
		}
	}
	return "", errors.New("Go SSR service file differs from its generated definition")
}

func checkGoSSREffectiveUnit(u Unit, path, savedCommand, generationID string, recovery bool, p map[string]string, pids map[int]string, alternatives []string) error {
	if p["FragmentPath"] != path || !goSSRExecStartMatches(p["ExecStart"], append([]string{u.Command}, alternatives...)) {
		return errors.New("Go SSR has a different effective service command")
	}
	if u.Command == savedCommand && p["NeedDaemonReload"] == "no" &&
		goSSRExecStartMatches(p["ExecStart"], []string{u.Command}) {
		return nil
	}
	// A crash can leave the exact target file beside the exact previous DB
	// command and loaded definition. Match both, and require the owned hold
	// plus a drained service before recognizing this intermediate state.
	if recovery && generationID != "" && len(alternatives) > 0 && p["DropInPaths"] == barrierPath(u) &&
		(p["NeedDaemonReload"] == "yes" || p["NeedDaemonReload"] == "no") &&
		(p["ActiveState"] == "inactive" || p["ActiveState"] == "failed") && p["MainPID"] == "0" && len(pids) == 0 {
		return nil
	}
	return errors.New("Go SSR service changed or needs a systemd reload before maintenance")
}

func goSSRExecStartMatches(raw string, commands []string) bool {
	if strings.Count(raw, "{ path=") != 1 {
		return false
	}
	for _, command := range commands {
		if strings.HasPrefix(raw, "{ path=/usr/bin/env ; argv[]="+command+" ; ") {
			return true
		}
	}
	return false
}

// Repoint only held and fully stopped SSR units. Write the filesystem first,
// then compare-and-set the exact saved SQL command. Either exact intermediate
// observation can be recovered using the existing generation and start hold.
func rebindGoSSR(ctx context.Context, g Generation, target nodeExecutable) error {
	var rebound []Unit
	for _, reviewed := range g.executionImpact().Units {
		if reviewed.GoSSR == nil {
			continue
		}
		u, commands, err := readGoSSRUnit(ctx, reviewed, g.beforeDrainExecutables())
		if err != nil {
			return err
		}
		if !sameGoSSRBinding(reviewed, u) {
			return ErrChanged
		}
		if err := verifyBarrier(u, g.ID); err != nil {
			return err
		}
		next, err := goSSRCommandAt(u, target)
		if err != nil || !slices.Contains(commands, next) {
			return errors.New("Go SSR target is outside the reviewed Node.js releases")
		}
		observed, err := observeUnitWithSSR(ctx, u, g.ID, true, commands)
		if err != nil {
			return err
		}
		if observed.MainPID != 0 || len(observed.PIDs) > 0 || (observed.State != "inactive" && observed.State != "failed") {
			return errors.New("Go SSR must finish stopping before switching Node.js")
		}
		if observed.Enabled != reviewed.Enabled {
			return errors.New("Go SSR enablement changed during maintenance")
		}
		if observed.Command != next {
			path := filepath.Join("/etc/systemd/system", u.Name)
			if err := durableWrite(path, []byte(daemon.LaravelServiceDefinition(u.ID, next, u.Directory)), 0644, false); err != nil {
				return err
			}
		}
		result, err := database.DB.ExecContext(ctx, `UPDATE daemons SET command=?
			WHERE id=? AND site_id=? AND managed_kind=? AND directory=? AND command=?`,
			next, u.ID, u.SiteID, laravelgo.SSRKind, u.Directory, u.Command)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return ErrChanged
		}
		u.Command = next
		rebound = append(rebound, u)
	}
	if len(rebound) == 0 {
		return nil
	}
	if _, err := syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", "daemon-reload"); err != nil {
		return err
	}
	for _, u := range rebound {
		observed, err := observeUnit(ctx, u, g.ID, true)
		if err != nil {
			return err
		}
		if observed.MainPID != 0 || len(observed.PIDs) > 0 || (observed.State != "inactive" && observed.State != "failed") {
			return errors.New("Go SSR started before Node.js maintenance allowed it")
		}
	}
	return nil
}

func verifyGoSSRAt(ctx context.Context, u Unit, executable nodeExecutable) error {
	if u.MainPID == 0 || u.PIDs[u.MainPID] == "" {
		return errors.New("Go SSR has no identified main process")
	}
	actual, err := os.Readlink(processExePath(u.MainPID))
	if err != nil {
		return err
	}
	if actual != executable.Path {
		return errors.New("Go SSR has not loaded the selected Node.js binary")
	}
	return laravelgoruntime.VerifyGoSSRHealth(ctx, u.ID, executable.Path, u.GoSSR.Host, u.Port)
}

func goSSRReviewBlocker(u Unit, err error) string {
	return fmt.Sprintf("Go SSR on %s needs attention before updating Node.js. %v", u.Domain, err)
}
