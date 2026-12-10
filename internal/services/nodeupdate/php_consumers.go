package nodeupdate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/phpupdate"
	sitepkg "fluxo/internal/services/site"
	"fluxo/internal/syscmd"
)

// This belongs to the Node generation. PHP package history is never fabricated
// or edited when coordinating these consumers for a Node-only switch.
var phpUnitName = regexp.MustCompile(`^fluxo-daemon-[1-9][0-9]*(?:-[1-9][0-9]*)?\.service$`)

type PHPState struct {
	Evidence *phpupdate.MaintenanceEvidence          `json:"evidence,omitempty"`
	Schema   int                                     `json:"schema"`
	Original []phpupdate.MaintenanceConsumer         `json:"original"`
	Attempt  map[string]phpupdate.MaintenanceRuntime `json:"attempt"`
	Stops    map[string]phpupdate.MaintenanceStop    `json:"stops"`
	Resumes  map[string]phpupdate.MaintenanceResume  `json:"resumes"`
}
type phpBarrier struct {
	ManagedStop *phpupdate.ManagedStopPolicy `json:"managed_stop,omitempty"`
	Unit        string                       `json:"unit"`
	Generation  string                       `json:"generation"`
	Original    map[string]string            `json:"original"`
	Releasing   bool                         `json:"releasing,omitempty"`
}

func phpBarrierUnit(name string) Unit { return Unit{Name: name} }
func phpBarrierContent(name, id string) string {
	return phpBarrierContentFor(name, id, nil)
}
func phpBarrierContentFor(name, id string, policy *phpupdate.ManagedStopPolicy) string {
	content := strings.Replace(barrierContent(phpBarrierUnit(name), id), "KillMode=control-group", "KillMode="+phpupdate.ManagedKillMode(policy), 1)
	if policy != nil {
		content = strings.Replace(content, "KillSignal=SIGTERM", "KillSignal="+policy.Signal, 1)
	}
	return content
}

func readPHPBarrier(name string) (phpBarrier, error) {
	var b phpBarrier
	var raw string
	if err := database.DB.QueryRow("SELECT payload FROM node_update_php_barriers WHERE unit=?", name).Scan(&raw); err != nil {
		return b, err
	}
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		return b, err
	}
	if b.Unit != name || !phpUnitName.MatchString(name) || b.Generation == "" || b.Original == nil {
		return b, errors.New("Invalid Node-owned PHP hold")
	}
	if err := b.ManagedStop.Validate(); err != nil {
		return b, err
	}
	return b, nil
}
func normalizePHPBarrier(name, id string, p map[string]string) (map[string]string, error) {
	b, err := readPHPBarrier(name)
	if errors.Is(err, sql.ErrNoRows) {
		if p["DropInPaths"] != "" {
			return nil, errors.New("Unrecognized PHP consumer override")
		}
		return p, nil
	}
	if err != nil {
		return nil, err
	}
	if b.Generation != id || id == "" {
		return nil, errors.New("PHP consumer hold belongs to another generation")
	}
	path := barrierPath(phpBarrierUnit(name))
	data, e := os.ReadFile(path)
	if e == nil {
		if err = trustedPath(path); err != nil {
			return nil, err
		}
		if string(data) != phpBarrierContentFor(name, id, b.ManagedStop) || p["DropInPaths"] != path {
			return nil, errors.New("PHP consumer hold changed")
		}
		for key, want := range map[string]string{"Restart": "no", "KillMode": "mixed", "KillSignal": "15", "SendSIGKILL": "no", "TimeoutStopUSec": "infinity"} {
			got := p[key]
			if key == "KillMode" {
				want = phpupdate.ManagedKillMode(b.ManagedStop)
			}
			if key == "KillSignal" {
				signal := "SIGTERM"
				if b.ManagedStop != nil {
					signal = b.ManagedStop.Signal
				}
				want = map[string]string{"SIGHUP": "1", "SIGINT": "2", "SIGQUIT": "3", "SIGTERM": "15"}[signal]
				if value, ok := map[string]string{"SIGHUP": "1", "SIGINT": "2", "SIGQUIT": "3", "SIGTERM": "15"}[got]; ok {
					got = value
				}
			}
			if got != want {
				return nil, fmt.Errorf("PHP consumer hold is not effective (%s)", key)
			}
		}
		for _, key := range []string{"Restart", "KillMode", "KillSignal", "SendSIGKILL", "TimeoutStopUSec", "DropInPaths"} {
			p[key] = b.Original[key]
		}
	} else if !os.IsNotExist(e) {
		return nil, e
	} else if p["DropInPaths"] != "" {
		return nil, errors.New("PHP hold journal does not match systemd")
	}
	return p, nil
}

func phpNodeProcess(roots []string) func(phpupdate.MaintenanceRuntime, int) (bool, error) {
	return phpNodeProcessAt(officialExecutables(roots))
}
func phpNodeProcessAt(executables []nodeExecutable) func(phpupdate.MaintenanceRuntime, int) (bool, error) {
	return func(u phpupdate.MaintenanceRuntime, pid int) (bool, error) {
		path := fmt.Sprintf("/proc/%d/exe", pid)
		exe, err := os.Readlink(path)
		if err != nil {
			return false, err
		}
		if filepath.Base(strings.TrimSuffix(exe, " (deleted)")) != "node" && filepath.Base(exe) != "nodejs" {
			return false, nil
		}
		actual, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		matched := false
		for _, executable := range executables {
			expected, e := executable.info()
			if e == nil && os.SameFile(actual, expected) && exe == executable.Path {
				matched = true
			}
		}
		if !matched {
			return false, errors.New("PHP consumer has an unauthenticated Node.js child")
		}
		key, e := processKey(pid)
		if e != nil {
			return false, e
		}
		if u.PIDs[pid] != key {
			return false, errors.New("PHP Node.js child changed during inspection")
		}
		// With a live controller, prove ancestry as well as cgroup membership.
		if u.MainPID > 0 {
			cursor := pid
			seen := map[int]bool{}
			for cursor != u.MainPID {
				if cursor <= 1 || seen[cursor] || u.PIDs[cursor] == "" {
					return false, errors.New("Node.js process is not the PHP controller's descendant")
				}
				seen[cursor] = true
				stat, e := os.ReadFile(fmt.Sprintf("/proc/%d/stat", cursor))
				if e != nil {
					return false, e
				}
				end := strings.LastIndex(string(stat), ")")
				if end < 0 {
					return false, ErrChanged
				}
				fields := strings.Fields(string(stat)[end+1:])
				if len(fields) < 2 {
					return false, ErrChanged
				}
				cursor, e = strconv.Atoi(fields[1])
				if e != nil {
					return false, e
				}
			}
		}
		return true, nil
	}
}

func inspectPHPConsumers(ctx context.Context, roots []string, id string, node []Unit, original *Impact) ([]phpupdate.MaintenanceConsumer, []string, error) {
	return inspectPHPConsumersAt(ctx, officialExecutables(roots), id, node, original)
}
func inspectPHPConsumersAt(ctx context.Context, executables []nodeExecutable, id string, node []Unit, original *Impact) ([]phpupdate.MaintenanceConsumer, []string, error) {
	exempt := map[int]bool{}
	for _, u := range node {
		exempt[u.ID] = true
	}
	policy := phpupdate.ManagedProcessPolicy
	if original != nil && original.PHPPolicy == 1 {
		policy = 0
	}
	if original != nil && (original.PHPPolicy < 0 || original.PHPPolicy > phpupdate.ManagedProcessPolicy) {
		return nil, nil, ErrChanged
	}
	set, reasons, err := phpupdate.InspectMaintenanceConsumers(ctx, exempt, phpupdate.MaintenanceInspection{Policy: policy, OnlyPHPSites: true, Recovery: original != nil, Normalize: func(name string, p map[string]string) (map[string]string, error) {
		return normalizePHPBarrier(name, id, p)
	}, AdditionalProcess: phpNodeProcessAt(executables)})
	if err != nil {
		return set, reasons, err
	}
	known := map[string]bool{}
	for _, c := range set {
		for _, u := range c.Units {
			known[u.Runtime.Name] = true
		}
	}
	rows, e := database.DB.QueryContext(ctx, "SELECT unit,generation_id FROM node_update_php_barriers")
	if e != nil {
		return set, reasons, e
	}
	for rows.Next() {
		var name, owner string
		if e = rows.Scan(&name, &owner); e != nil {
			rows.Close()
			return set, reasons, e
		}
		if owner != id || id == "" || !known[name] {
			reasons = append(reasons, "Unknown or foreign Node-owned PHP consumer hold: "+name)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return set, reasons, e
	}
	if original != nil && original.PHPPolicy > 0 {
		if !phpupdate.SameMaintenanceConsumers(set, original.PHP) {
			reasons = append(reasons, "PHP consumer configuration changed since the retained review")
			return set, reasons, nil
		}
		for i := range set {
			for j := range set[i].Units {
				set[i].Units[j].Runtime.Active = original.PHP[i].Units[j].Runtime.Active
			}
		}
	}
	return set, reasons, nil
}

func samePHPIntent(a, b []phpupdate.MaintenanceConsumer) bool {
	if !phpupdate.SameMaintenanceConsumers(a, b) {
		return false
	}
	for i := range a {
		for j := range a[i].Units {
			if a[i].Units[j].Runtime.Active != b[i].Units[j].Runtime.Active {
				return false
			}
		}
	}
	return true
}

// Shared by replacement admission and execution. Reading a known schema alone
// cannot authorize a worker that would interpret a different stop policy.
func validatePHPStateContract(g Generation) error {
	impact := g.executionImpact()
	wantSchema := 1
	switch impact.PHPPolicy {
	case 0, 1:
		for _, c := range impact.PHP {
			if c.Consumer.Protocol == "managed-service-v1" {
				return ErrChanged
			}
			for _, u := range c.Units {
				if u.Runtime.ManagedStop != nil {
					return ErrChanged
				}
			}
		}
	case phpupdate.ManagedProcessPolicy:
		wantSchema = 2
	default:
		return ErrChanged
	}
	if err := phpupdate.ValidateMaintenanceResumes(impact.PHP, nil); err != nil {
		return err
	}
	if g.PHPState == nil {
		return nil
	}
	s := g.PHPState
	if s.Schema != wantSchema || s.Stops == nil || s.Resumes == nil || !samePHPIntent(impact.PHP, s.Original) {
		return errors.New("PHP consumer coordination history is missing or changed")
	}
	if err := phpupdate.ValidateMaintenanceResumes(s.Original, s.Resumes); err != nil {
		return err
	}
	approved := map[string]phpupdate.MaintenanceRuntime{}
	for _, c := range s.Original {
		for _, u := range c.Units {
			approved[u.Runtime.Name] = u.Runtime
		}
	}
	for name, attempt := range s.Attempt {
		u, ok := approved[name]
		if !ok || attempt.Name != name || attempt.Natural != u.Natural || digest(attempt.ManagedStop) != digest(u.ManagedStop) {
			return ErrChanged
		}
	}
	return nil
}

func (m *Manager) preparePHPState(ctx context.Context, g *Generation) error {
	set := g.executionImpact().PHP
	if g.PHPState == nil {
		schema := 1
		if g.executionImpact().PHPPolicy == phpupdate.ManagedProcessPolicy {
			schema = 2
		}
		g.PHPState = &PHPState{Schema: schema, Original: set, Stops: map[string]phpupdate.MaintenanceStop{}, Resumes: map[string]phpupdate.MaintenanceResume{}}
	}
	s := g.PHPState
	if err := validatePHPStateContract(*g); err != nil {
		return err
	}
	previous := s.Attempt
	attempt := map[string]phpupdate.MaintenanceRuntime{}
	for _, c := range set {
		for _, u := range c.Units {
			now, err := phpupdate.ObserveMaintenanceUnit(ctx, u.Runtime)
			if err != nil {
				return err
			}
			now.Natural, now.ManagedStop = u.Runtime.Natural, u.Runtime.ManagedStop
			if err = phpupdate.ValidateMaintenanceProcesses(ctx, c, &now, phpNodeProcessAt(g.beforeDrainExecutables()), true); err != nil {
				return fmt.Errorf("Background process %s: %w", sitepkg.MaintenanceLabel(c.Consumer.Name, c.Domain), err)
			}
			if !u.Runtime.Active && (now.Active || len(now.PIDs) > 0) {
				return errors.New("A stopped PHP consumer started outside maintenance")
			}
			if stop := s.Stops[now.Name]; now.Octane != nil && stop.Delivery == "sent" && stop.Identity != now.PIDs[now.Octane.MasterPID] {
				s.Stops[now.Name] = phpupdate.MaintenanceStop{}
			}
			histories := []phpupdate.MaintenanceRuntime{previous[now.Name]}
			for _, original := range s.Original {
				for _, old := range original.Units {
					if old.Runtime.Name == now.Name {
						histories = append(histories, old.Runtime)
					}
				}
			}
			now, err = retainPHPDomain(now, histories...)
			if err != nil {
				return err
			}
			attempt[now.Name] = now
		}
	}
	// A rejected observation must not discard earlier drain evidence when the
	// caller persists recovery_required after this function returns an error.
	s.Attempt = attempt
	return saveGeneration(*g)
}

func (m *Manager) holdPHP(ctx context.Context, g *Generation) error {
	if err := holdPHPEvidence(ctx, g); err != nil {
		return err
	}
	for _, c := range g.executionImpact().PHP {
		for _, u := range c.Units {
			name := u.Runtime.Name
			if !phpUnitName.MatchString(name) {
				return ErrChanged
			}
			b, err := readPHPBarrier(name)
			if errors.Is(err, sql.ErrNoRows) {
				b = phpBarrier{ManagedStop: u.Runtime.ManagedStop, Unit: name, Generation: g.ID, Original: u.Definition}
				raw, e := json.Marshal(b)
				if e != nil {
					return e
				}
				if _, err = database.DB.Exec("INSERT INTO node_update_php_barriers(unit,generation_id,payload) VALUES(?,?,?)", name, g.ID, string(raw)); err != nil {
					return err
				}
			} else if err != nil {
				return err
			} else if b.Generation != g.ID || digest(b.Original) != digest(u.Definition) || digest(b.ManagedStop) != digest(u.Runtime.ManagedStop) {
				return ErrChanged
			}
			if b.Releasing {
				b.Releasing = false
				raw, _ := json.Marshal(b)
				if _, err = database.DB.Exec("UPDATE node_update_php_barriers SET payload=? WHERE unit=? AND generation_id=?", string(raw), name, g.ID); err != nil {
					return err
				}
			}
			path := barrierPath(phpBarrierUnit(name))
			if err = durableDirectory(filepath.Dir(path), 0755); err != nil {
				return err
			}
			if err = durableWrite(path, []byte(phpBarrierContentFor(name, g.ID, b.ManagedStop)), 0644, true); err != nil {
				return err
			}
			if err = os.Remove(permitPath(phpBarrierUnit(name), g.ID)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	_, err := syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", "daemon-reload")
	return err
}

func (m *Manager) verifyPHPHold(ctx context.Context, g *Generation, u phpupdate.MaintenanceUnit) error {
	b, e := readPHPBarrier(u.Runtime.Name)
	if e != nil {
		return e
	}
	if b.Generation != g.ID || digest(b.ManagedStop) != digest(u.Runtime.ManagedStop) {
		return ErrChanged
	}
	if !b.Releasing {
		if _, e = os.Stat(barrierPath(phpBarrierUnit(b.Unit))); e != nil {
			return e
		}
	}

	out, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/systemctl", "show", u.Runtime.Name, "--property=Id,FragmentPath,DropInPaths,ExecStart,ExecStartPre,ExecStartPost,ExecStop,ExecStopPost,ExecReload,ExecSearchPath,PassEnvironment,User,Group,WorkingDirectory,Type,KillMode,KillSignal,SendSIGKILL,TimeoutStopUSec,Restart,Environment,EnvironmentFiles,RootDirectory,RootImage,NeedDaemonReload")
	if err != nil {
		return err
	}
	p := properties(out)
	if p["NeedDaemonReload"] != "no" {
		return errors.New("PHP maintenance hold is not loaded")
	}
	delete(p, "NeedDaemonReload")
	p, err = normalizePHPBarrier(u.Runtime.Name, g.ID, p)
	if err != nil {
		return err
	}
	for k, v := range p {
		if strings.HasPrefix(k, "Exec") {
			p[k], _, _ = strings.Cut(v, "; start_time=")
		}
	}
	if digest(p) != digest(u.Definition) {
		return errors.New("PHP consumer definition changed during Node.js maintenance")
	}
	return nil
}

func (m *Manager) drainPHP(ctx context.Context, g *Generation) error {
	for _, c := range g.executionImpact().PHP {
		for _, u := range c.Units {
			if err := m.verifyPHPHold(ctx, g, u); err != nil {
				return err
			}
			attempt, ok := g.PHPState.Attempt[u.Runtime.Name]
			if !ok || attempt.Natural != u.Runtime.Natural || digest(attempt.ManagedStop) != digest(u.Runtime.ManagedStop) {
				return ErrChanged
			}
			// Active in the attempt describes observation, while the stop
			// protocol needs immutable original running/stopped intent. A
			// failed/draining original active unit remains eligible to drain.
			attempt.Active = u.Runtime.Active
			stop := g.PHPState.Stops[u.Runtime.Name]
			if err := phpupdate.StopMaintenanceConsumer(ctx, g.Head, attempt, &stop, func() error { g.PHPState.Stops[u.Runtime.Name] = stop; return saveGeneration(*g) }); err != nil {
				return err
			}
		}
	}
	started := time.Now()
	var attempts []phpupdate.MaintenanceRuntime
	for _, u := range g.PHPState.Attempt {
		attempts = append(attempts, u)
	}
	deadline := time.NewTimer(phpupdate.MaintenanceDrainWindow(attempts))
	defer deadline.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		ready := true
		for _, c := range g.executionImpact().PHP {
			for _, u := range c.Units {
				if err := m.verifyPHPHold(ctx, g, u); err != nil {
					return err
				}
				old := g.PHPState.Attempt[u.Runtime.Name]
				now, err := phpupdate.ObserveMaintenanceUnit(ctx, old)
				if err != nil {
					return err
				}
				retained, e := retainPHPDomain(now, old)
				if e != nil {
					return e
				}
				if digest(retained.PIDs) != digest(old.PIDs) {
					old.PIDs = retained.PIDs
					g.PHPState.Attempt[old.Name] = old
					if e = saveGeneration(*g); e != nil {
						return e
					}
				}
				drained, err := phpupdate.MaintenanceDrained(old, now)
				if err != nil {
					return err
				}
				if !drained {
					if err := phpupdate.MaintenanceStopExpired(old, time.Since(started), sitepkg.MaintenanceLabel(c.Consumer.Name, c.Domain)); err != nil {
						return err
					}
				}
				ready = ready && drained
			}
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("PHP consumers are still draining. Let them finish shutdown, then review recovery. Runtime holds remain in place; no work was force-killed")
		case <-tick.C:
		}
	}
}

func (m *Manager) resumePHP(ctx context.Context, g *Generation) error {
	if err := holdPHPEvidence(ctx, g); err != nil {
		return err
	}
	for _, c := range g.PHPState.Original {
		for _, u := range c.Units {
			if err := m.verifyPHPHold(ctx, g, u); err != nil {
				return err
			}
			dispatch := func() error {
				unit := phpBarrierUnit(u.Runtime.Name)
				if err := resetFailedForStart(ctx, unit.Name); err != nil {
					return err
				}
				if err := durableDirectory(filepath.Dir(permitPath(unit, g.ID)), 0755); err != nil {
					return err
				}
				if err := durableWrite(permitPath(unit, g.ID), []byte(g.ID+"\n"), 0644, false); err != nil {
					return err
				}
				_, err := syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", "start", "--no-block", unit.Name)
				return err
			}
			if u.Runtime.Natural {
				if err := phpupdate.ResumeMaintenanceNatural(ctx, g.PHPState.Evidence, g.PHPState.Resumes, u.Runtime, func(resumes map[string]phpupdate.MaintenanceResume) error {
					g.PHPState.Resumes = resumes
					return saveGeneration(*g)
				}, dispatch); err != nil {
					return err
				}
			} else if u.Runtime.Active {
				if err := dispatch(); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

func (m *Manager) verifyPHP(ctx context.Context, g *Generation, targetRoot string) error {
	return m.verifyPHPAt(ctx, g, officialExecutable(targetRoot))
}
func (m *Manager) verifyPHPAt(ctx context.Context, g *Generation, executable nodeExecutable) error {
	if err := phpupdate.ValidateMaintenancePHP(ctx, g.executionImpact().PHP); err != nil {
		return err
	}
	deadline := time.NewTimer(45 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	stable := map[string]time.Time{}
	identities := map[string]string{}
	for {
		ready := true
		var initializing error
		for _, c := range g.PHPState.Original {
			for _, u := range c.Units {
				if err := m.verifyPHPHold(ctx, g, u); err != nil {
					return err
				}
				out, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/systemctl", "show", u.Runtime.Name, "--property=UnitFileState")
				if err != nil {
					return err
				}
				if properties(out)["UnitFileState"] != u.Enabled {
					return errors.New("PHP consumer enablement changed")
				}
				now, err := phpupdate.ObserveMaintenanceUnit(ctx, u.Runtime)
				if err != nil {
					return err
				}
				if !u.Runtime.Active {
					drained, e := phpupdate.MaintenanceDrained(u.Runtime, now)
					if e != nil || !drained {
						return errors.New("A previously stopped PHP consumer was started")
					}
					continue
				}
				if u.Runtime.Natural {
					ok, completed, e := phpupdate.MaintenanceNaturalReady(ctx, g.PHPState.Evidence, g.PHPState.Resumes, u.Runtime, func(resumes map[string]phpupdate.MaintenanceResume) error {
						g.PHPState.Resumes = resumes
						return saveGeneration(*g)
					})
					if e != nil {
						return e
					}
					if !ok {
						ready = false
						continue
					}
					if completed {
						continue
					}
				}
				if !now.Active {
					ready = false
					continue
				}
				identity, err := phpupdate.MaintenanceHealthIdentity(ctx, c, now, phpNodeProcessAt([]nodeExecutable{executable}))
				if errors.Is(err, phpupdate.ErrLaravelSignalsInitializing) || c.Consumer.Kind == "laravel_nightwatch" && errors.Is(err, phpupdate.ErrConsumerListenerMissing) {
					// Type=simple can become active before Laravel has booted or
					// Nightwatch has bound its port. Every sample still validates
					// the full controller/process/hold contract. Only absence of
					// readiness retries; foreign listener ownership stays fatal.
					initializing = fmt.Errorf("Background process %s: %w", sitepkg.MaintenanceLabel(c.Consumer.Name, c.Domain), err)
					if c.Consumer.Kind == "laravel_nightwatch" && errors.Is(err, phpupdate.ErrConsumerListenerMissing) {
						initializing = fmt.Errorf("Background process %s: %w (managed port %d)", sitepkg.MaintenanceLabel(c.Consumer.Name, c.Domain), err, c.Consumer.Port)
					}
					delete(identities, now.Name)
					delete(stable, now.Name)
					ready = false
					continue
				}
				if errors.Is(err, phpupdate.ErrMaintenanceObservationChanged) {
					ready = false // Refresh the full observation; no pass on partial evidence.
					continue
				}
				if err != nil {
					return fmt.Errorf("Background process %s: %w", sitepkg.MaintenanceLabel(c.Consumer.Name, c.Domain), err)
				}
				if identities[now.Name] != identity {
					identities[now.Name] = identity
					stable[now.Name] = time.Now()
				}
				if time.Since(stable[now.Name]) < 3*time.Second {
					ready = false
				}
			}
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			if initializing != nil {
				return fmt.Errorf("%w: %v", ctx.Err(), initializing)
			}
			return ctx.Err()
		case <-deadline.C:
			if initializing != nil {
				return fmt.Errorf("PHP consumers did not verify after the Node.js switch: %w", initializing)
			}
			return errors.New("PHP consumers did not verify after the Node.js switch; review recovery without replaying uncertain Artisan work")
		case <-tick.C:
		}
	}
}

func (m *Manager) releasePHP(ctx context.Context, g *Generation) error {
	for _, c := range g.executionImpact().PHP {
		for _, u := range c.Units {
			b, err := readPHPBarrier(u.Runtime.Name)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if b.Generation != g.ID {
				return ErrChanged
			}
			if err = m.verifyPHPHold(ctx, g, u); err != nil {
				return err
			}
			b.Releasing = true
			raw, _ := json.Marshal(b)
			res, err := database.DB.Exec("UPDATE node_update_php_barriers SET payload=? WHERE unit=? AND generation_id=?", string(raw), b.Unit, g.ID)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n != 1 {
				return ErrChanged
			}
			path := barrierPath(phpBarrierUnit(b.Unit))
			if err = os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err = syncDir(filepath.Dir(path)); err != nil {
				return err
			}
			if _, err = syscmd.Run(ctx, 10*time.Second, "/usr/bin/systemctl", "daemon-reload"); err != nil {
				return err
			}
			// The journal remains until the unmodified effective contract is checked.
			if err = m.verifyPHPHold(ctx, g, u); err != nil {
				return err
			}
			if _, err = database.DB.Exec("DELETE FROM node_update_php_barriers WHERE unit=? AND generation_id=?", b.Unit, g.ID); err != nil {
				return err
			}
			if err = os.Remove(permitPath(phpBarrierUnit(b.Unit), g.ID)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return phpupdate.ReleaseMaintenanceEvidence(ctx, "node", g.ID, g.PHPState.Evidence, nil, func() error { return saveGeneration(*g) })
}

func holdPHPEvidence(ctx context.Context, g *Generation) error {
	if g.PHPState == nil {
		return errors.New("Missing PHP consumer coordination")
	}
	var units []phpupdate.MaintenanceRuntime
	for _, c := range g.PHPState.Original {
		for _, u := range c.Units {
			units = append(units, u.Runtime)
		}
	}
	return phpupdate.HoldMaintenanceEvidence(ctx, "node", g.ID, units, &g.PHPState.Evidence, func() error { return saveGeneration(*g) })
}

// A new cgroup observation cannot disprove the lifetime of a previously
// recorded descendant. Retain it until boot/start evidence proves it gone.
func retainPHPDomain(current phpupdate.MaintenanceRuntime, history ...phpupdate.MaintenanceRuntime) (phpupdate.MaintenanceRuntime, error) {
	merged := map[int]string{}
	for pid, key := range current.PIDs {
		merged[pid] = key
	}
	for _, old := range history {
		for pid, key := range old.PIDs {
			if merged[pid] != "" {
				continue
			}
			observed, err := processKey(pid)
			if os.IsNotExist(err) {
				continue
			}
			if err != nil {
				return current, err
			}
			if observed == key {
				merged[pid] = key
			}
		}
	}
	current.PIDs = merged
	return current, nil
}
