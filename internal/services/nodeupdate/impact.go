package nodeupdate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/daemon"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/nodetoolchain"
	"fluxo/internal/services/phpupdate"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/services/site"
	"fluxo/internal/syscmd"
)

func properties(raw string) map[string]string {
	p := map[string]string{}
	for _, line := range strings.Split(raw, "\n") {
		k, v, ok := strings.Cut(line, "=")
		if ok {
			p[k] = v
		}
	}
	return p
}
func bootID() (string, error) {
	b, e := os.ReadFile("/proc/sys/kernel/random/boot_id")
	return strings.TrimSpace(string(b)), e
}
func processKey(pid int) (string, error) {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return "", err
	}
	i := strings.LastIndex(string(b), ")")
	if i < 0 {
		return "", errors.New("Invalid process identity")
	}
	f := strings.Fields(string(b)[i+1:])
	if len(f) < 20 {
		return "", errors.New("Incomplete process identity")
	}
	boot, err := bootID()
	return boot + ":" + f[19], err
}
func groupPIDs(group string) (map[int]string, error) {
	result := map[int]string{}
	if group == "" {
		return result, nil
	}
	if filepath.Clean(group) != group || !strings.HasPrefix(group, "/system.slice/") || strings.Contains(group, "..") {
		return nil, errors.New("Unsupported application cgroup")
	}
	err := filepath.WalkDir(filepath.Join("/sys/fs/cgroup", group), func(p string, d os.DirEntry, e error) error {
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		if d.IsDir() || d.Name() != "cgroup.procs" {
			return nil
		}
		b, e := os.ReadFile(p)
		if os.IsNotExist(e) {
			return nil
		}
		if e != nil {
			return e
		}
		for _, s := range strings.Fields(string(b)) {
			pid, e := strconv.Atoi(s)
			if e != nil || pid <= 0 {
				return errors.New("Invalid application process")
			}
			key, e := processKey(pid)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return e
			}
			result[pid] = key
		}
		return nil
	})
	return result, err
}
func inspectUnit(ctx context.Context, u Unit, generationID string) (Unit, error) {
	return observeUnit(ctx, u, generationID, false)
}

// Recovery authenticates the same service contract as a healthy apply, but
// does not require a failed or draining service to repair itself first.
func observeUnit(ctx context.Context, u Unit, generationID string, recovery bool) (Unit, error) {
	return observeUnitWithSSR(ctx, u, generationID, recovery, nil)
}

func observeUnitWithSSR(ctx context.Context, u Unit, generationID string, recovery bool, alternatives []string) (Unit, error) {
	service := filepath.Join("/etc/systemd/system", u.Name)
	if err := trustedPath(service); err != nil {
		return u, err
	}
	var raw string
	var err error
	savedCommand := u.Command
	if u.GoSSR != nil {
		raw, err = daemon.ReadLaravelServiceDefinition(u.ID)
		if err != nil {
			return u, err
		}
		u.Command, err = matchGoSSRDefinition(u, raw, alternatives)
		if err != nil {
			return u, err
		}
	} else {
		content, err := os.ReadFile(service)
		if err != nil {
			return u, err
		}
		raw = string(content)
		if raw != daemon.NodeServiceDefinition(u.ID, u.Command, u.Directory) {
			return u, fmt.Errorf("Custom service definition for %s requires manual maintenance", u.Domain)
		}
	}
	u.Definition = digest(raw)
	unitProperties := "LoadState,ActiveState,SubState,MainPID,ControlGroup,UnitFileState,DropInPaths,User,Group,Type,WorkingDirectory,Environment,EnvironmentFiles,ExecSearchPath,ExecStartPre,ExecStartPost,ExecStop,ExecStopPost,RootDirectory,RootImage,KillMode,KillSignal,SendSIGKILL,TimeoutStopUSec,Restart"
	if u.GoSSR != nil {
		unitProperties += ",FragmentPath,NeedDaemonReload,ExecStart"
	}
	out, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/systemctl", "show", u.Name, "--property="+unitProperties)
	if err != nil {
		return u, err
	}
	p := properties(out)
	if p["LoadState"] != "loaded" || p["User"] != "fluxo" || p["Group"] != "" || p["Type"] != "simple" || p["WorkingDirectory"] != u.Directory {
		return u, errors.New("Unsupported effective Node.js service")
	}
	for _, key := range []string{"Environment", "EnvironmentFiles", "ExecSearchPath", "ExecStartPre", "ExecStartPost", "ExecStop", "ExecStopPost", "RootDirectory", "RootImage"} {
		if p[key] != "" {
			return u, fmt.Errorf("Custom %s on %s requires manual maintenance", key, u.Domain)
		}
	}
	drop := p["DropInPaths"]
	if generationID == "" && drop != "" {
		return u, errors.New("Custom Node.js service drop-ins require manual maintenance")
	}
	if generationID != "" {
		if drop != "" && drop != barrierPath(u) {
			return u, errors.New("Node.js recovery service drop-ins changed")
		}
		var owner string
		err = database.DB.QueryRow("SELECT generation_id FROM node_update_barriers WHERE unit=?", u.Name).Scan(&owner)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return u, err
		}
		if owner != "" && owner != generationID {
			return u, errors.New("Node.js start barrier belongs to another generation")
		}
		_, statErr := os.Lstat(barrierPath(u))
		if statErr == nil || drop != "" {
			if owner != generationID {
				return u, errors.New("Node.js start barrier has no matching journal")
			}
			if err = verifyBarrier(u, generationID); err != nil {
				return u, err
			}
		} else if !os.IsNotExist(statErr) {
			return u, statErr
		}
	}
	group := "/system.slice/" + u.Name
	if p["ControlGroup"] != "" && p["ControlGroup"] != group {
		return u, errors.New("Unexpected Node.js service cgroup")
	}
	pids, err := groupPIDs(group)
	if err != nil {
		return u, err
	}
	if u.GoSSR != nil {
		if err := checkGoSSREffectiveUnit(u, service, savedCommand, generationID, recovery, p, pids, alternatives); err != nil {
			return u, err
		}
	}
	return observeUnitState(u, p, pids, recovery)
}

func observeUnitState(u Unit, p map[string]string, pids map[int]string, recovery bool) (Unit, error) {
	u.State, u.SubState = p["ActiveState"], p["SubState"]
	if recovery {
		switch u.State {
		case "active", "inactive", "failed", "activating", "deactivating":
		default:
			return u, errors.New("Unsupported Node.js recovery service state")
		}
	} else if u.State != "active" && u.State != "inactive" {
		return u, fmt.Errorf("%s is failed or changing state; stop or repair it before review", u.Domain)
	}
	if !recovery && u.State == "active" && u.SubState != "running" {
		return u, errors.New("Node.js service is not stably running")
	}
	u.Active = u.State == "active"
	u.Enabled = p["UnitFileState"]
	if u.Enabled != "enabled" && u.Enabled != "disabled" && u.Enabled != "static" {
		return u, errors.New("Masked or unsupported Node.js service state")
	}
	var err error
	u.MainPID, err = strconv.Atoi(p["MainPID"])
	if err != nil {
		return u, err
	}
	u.PIDs = pids
	if u.MainPID < 0 || u.MainPID != 0 && u.PIDs[u.MainPID] == "" || !recovery && u.Active && u.MainPID == 0 {
		return u, errors.New("Node.js main process cannot be identified")
	}
	if !recovery && !u.Active && len(u.PIDs) > 0 {
		return u, errors.New("Node.js service still has draining processes")
	}
	return u, nil
}
func inspectImpact(ctx context.Context, nodeRoot, generationID string) (Impact, error) {
	return inspectConsumers(ctx, []string{nodeRoot}, generationID, nil, observeUnit)
}

func inspectRecoveryImpact(ctx context.Context, g Generation) (Impact, error) {
	// Both retained trees can have live processes after an interrupted switch.
	// Never accept a process merely because it has a plausible executable name.
	roots := []string{}
	for _, r := range []nodetoolchain.Release{g.Plan.Before.Release, g.Plan.After} {
		root := filepath.Join(nodetoolchain.NodeRoot(), "v"+r.Version)
		hash, err := nodetoolchain.TreeDigest(root)
		if err != nil || hash != r.TreeSHA256 {
			return Impact{}, errors.New("Retained Node.js release needs manual repair")
		}
		roots = append(roots, root)
	}
	original := g.executionImpact()
	impact, err := inspectConsumers(ctx, roots, g.ID, &original, observeUnit)
	if g.PHPState != nil {
		impact.PHPResumes = g.PHPState.Resumes
	}
	return impact, err
}

func inspectConsumers(ctx context.Context, roots []string, generationID string, original *Impact, observe func(context.Context, Unit, string, bool) (Unit, error)) (Impact, error) {
	return inspectConsumersAt(ctx, officialExecutables(roots), generationID, original, observe)
}
func inspectConsumersAt(ctx context.Context, executables []nodeExecutable, generationID string, original *Impact, observe func(context.Context, Unit, string, bool) (Unit, error)) (Impact, error) {
	impact := Impact{PHPPolicy: phpupdate.ManagedProcessPolicy, Sites: []Site{}, Units: []Unit{}, BlockedReasons: []string{}}
	if original != nil && original.PHPPolicy > 0 {
		impact.PHPPolicy = original.PHPPolicy
	}
	rows, err := database.DB.Query(`SELECT id,domain,COALESCE(node_mode,''),COALESCE(app_type,''),COALESCE(deletion_status,'') FROM sites ORDER BY id`)
	if err != nil {
		return impact, err
	}
	for rows.Next() {
		var s Site
		var deleting string
		if err = rows.Scan(&s.ID, &s.Domain, &s.Mode, &s.AppType, &deleting); err != nil {
			rows.Close()
			return impact, err
		}
		if deleting != "" {
			impact.BlockedReasons = append(impact.BlockedReasons, "Wait for deletion of "+s.Domain+" to finish")
		}
		impact.Sites = append(impact.Sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return impact, err
	}
	for _, s := range impact.Sites {
		if s.AppType != "node" || site.NormalizeNodeMode(s.Mode) != "server" {
			continue
		}
		var u Unit
		var kind, preset, pm, storedStart, strategy, base, user, signal string
		var instances, start, stop int
		err = database.DB.QueryRow(`SELECT d.id,d.command,d.directory,d.user,d.instances,d.start_seconds,d.stop_seconds,d.stop_signal,d.managed_kind,s.path,s.deployment_strategy,s.node_preset,s.package_manager,s.start_command,s.app_port FROM daemons d JOIN sites s ON s.id=d.site_id WHERE s.id=? AND d.name='Node.js'`, s.ID).Scan(&u.ID, &u.Command, &u.Directory, &user, &instances, &start, &stop, &signal, &kind, &base, &strategy, &preset, &pm, &storedStart, &u.Port)
		if err != nil {
			impact.BlockedReasons = append(impact.BlockedReasons, "Managed Node.js application is missing for "+s.Domain)
			continue
		}
		u.SiteID, u.Domain, u.Name = s.ID, s.Domain, fmt.Sprintf("fluxo-daemon-%d.service", u.ID)
		expected := site.RenderNodeStartCommand(site.DefaultNodeStartCommand(preset, pm), u.Port)
		directory := base
		if strategy == "zero-downtime" {
			directory = filepath.Join(base, "current")
		}
		if kind != "node_app" || instances != 1 || start != 1 || stop != 15 || signal != "SIGTERM" || user != "fluxo" || u.Command != expected || u.Directory != directory || storedStart != "" && storedStart != site.DefaultNodeStartCommand(preset, pm) {
			impact.BlockedReasons = append(impact.BlockedReasons, "Custom Node.js command or daemon for "+s.Domain+" requires manual maintenance")
			continue
		}
		u, err = observe(ctx, u, generationID, original != nil)
		if err != nil {
			impact.BlockedReasons = append(impact.BlockedReasons, s.Domain+": "+err.Error())
			continue
		}
		// Even a stopped Bun launcher needs a receipt: it may run after reboot
		// or during recovery. A package-manager label never exempts its cgroup.
		if pm == "bun" {
			u.Bun, err = inspectManagedBun(ctx)
			if err != nil {
				impact.BlockedReasons = append(impact.BlockedReasons, s.Domain+": "+err.Error())
				continue
			}
		}
		u, err = inspectConsumerAt(ctx, u, executables, original)
		if err != nil {
			impact.BlockedReasons = append(impact.BlockedReasons, s.Domain+": "+err.Error())
			continue
		}
		impact.Units = append(impact.Units, u)
	}
	reasons, tasks, err := inspectCronInventoryDetailed(ctx, verifySchedulerAdmission, maintenancetask.Inspect)
	impact.ScheduledTasks = tasks
	if e := maintenancetask.Quiescent(ctx); e != nil {
		reasons = append(reasons, "Scheduled-job coordination: "+e.Error())
	}
	impact.BlockedReasons = append(impact.BlockedReasons, reasons...)
	if err != nil {
		return impact, err
	}
	if err := inspectBackgroundConsumersAt(ctx, executables, generationID, original, &impact); err != nil {
		return impact, err
	}
	err = inspectNodeProcessInventoryAt(ctx, executables, generationID, original != nil, &impact)
	return impact, err
}

func inspectBackgroundConsumersAt(ctx context.Context, executables []nodeExecutable, generationID string, original *Impact, impact *Impact) error {
	consumers, reasons, err := inspectPHPConsumersAt(ctx, executables, generationID, impact.Units, original)
	impact.PHP = consumers
	impact.BlockedReasons = append(impact.BlockedReasons, reasons...)
	if err != nil {
		return err
	}
	reasons, err = inspectDaemonInventoryWithSSR(ctx, impact.Units, [][]phpupdate.MaintenanceConsumer{impact.PHP}, func(u Unit) error {
		u, err := inspectGoSSRConsumer(ctx, u, executables, generationID, original)
		if err == nil {
			impact.Units = append(impact.Units, u)
		}
		return err
	})
	impact.BlockedReasons = append(impact.BlockedReasons, reasons...)
	return err
}

var inspectCompiledDaemon = laravelgoruntime.CheckCompiledRoleUnit

// Include every daemon, including global, orphan and duplicate records.
// Generated compiled roles require their exact site and systemd contract.
// The host process scan still blocks Node processes in their cgroups.
func inspectDaemonInventory(ctx context.Context, supported []Unit, phpSets ...[]phpupdate.MaintenanceConsumer) ([]string, error) {
	return inspectDaemonInventoryWithSSR(ctx, supported, phpSets, nil)
}

func inspectDaemonInventoryWithSSR(ctx context.Context, supported []Unit, phpSets [][]phpupdate.MaintenanceConsumer, includeGoSSR func(Unit) error) ([]string, error) {
	phpKnown := map[int]phpupdate.MaintenanceConsumer{}
	for _, set := range phpSets {
		for _, c := range set {
			phpKnown[c.Consumer.ID] = c
		}
	}
	known := map[int]Unit{}
	seen := map[int]bool{}
	for _, u := range supported {
		known[u.ID] = u
	}
	reasons := []string{}
	rows, err := database.DB.QueryContext(ctx, `SELECT d.id,d.site_id,COALESCE(d.name,''),COALESCE(d.managed_kind,''),COALESCE(s.domain,'') FROM daemons d LEFT JOIN sites s ON s.id=d.site_id ORDER BY d.id`)
	if err != nil {
		return reasons, err
	}
	defer rows.Close()
	type daemonRecord struct {
		id, siteID         int
		name, kind, domain string
	}
	var daemons []daemonRecord
	for rows.Next() {
		var d daemonRecord
		if err = rows.Scan(&d.id, &d.siteID, &d.name, &d.kind, &d.domain); err != nil {
			return reasons, err
		}
		daemons = append(daemons, d)
	}
	if err := rows.Err(); err != nil {
		return reasons, err
	}
	if err := rows.Close(); err != nil {
		return reasons, err
	}
	for _, d := range daemons {
		id, siteID, name, kind, domain := d.id, d.siteID, d.name, d.kind, d.domain
		if u, ok := known[id]; ok && id > 0 && siteID > 0 && u.Name == fmt.Sprintf("fluxo-daemon-%d.service", id) && kind == "node_app" && name == "Node.js" && siteID == u.SiteID {
			seen[id] = true
			continue
		}
		if c, ok := phpKnown[id]; ok && siteID == c.Consumer.SiteID && name == c.Consumer.Name && kind == c.Consumer.Kind {
			seen[id] = true
			continue
		}
		if kind == laravelgo.SSRKind && includeGoSSR != nil {
			u := Unit{ID: id, SiteID: siteID, Domain: domain, Name: fmt.Sprintf("fluxo-daemon-%d.service", id)}
			if err := includeGoSSR(u); err != nil {
				reasons = append(reasons, goSSRReviewBlocker(u, err))
			}
			continue
		}
		if kind == laravelgo.AppKind || kind == laravelgo.QueueKind || laravelrust.IsRole(kind) {
			if err := inspectCompiledDaemon(ctx, siteID, id, kind); err != nil {
				reasons = append(reasons, fmt.Sprintf("Background process %s could not be verified: %v", site.MaintenanceLabel(name, domain), err))
			}
			continue
		}
		reasons = append(reasons, fmt.Sprintf("Background process %s requires manual Node.js maintenance. Only inspected Node.js applications and qualified PHP consumers participate in automatic updates; stopping alone does not clear this blocker", site.MaintenanceLabel(name, domain)))
	}
	for _, u := range supported {
		if !seen[u.ID] {
			reasons = append(reasons, fmt.Sprintf("Inspected Node.js application on %s changed during consumer inventory; review again", u.Domain))
		}
	}
	for id, c := range phpKnown {
		if !seen[id] {
			reasons = append(reasons, fmt.Sprintf("Inspected PHP background process %s changed during inventory", site.MaintenanceLabel(c.Consumer.Name, c.Domain)))
		}
	}
	return reasons, nil
}

func verifySchedulerAdmission(ctx context.Context, id int, entry scheduler.Entry) error {
	actual, err := scheduler.Inspect(ctx, id)
	if err != nil || !actual.Ready || actual.Identity == "" || actual.Directory != entry.Directory {
		return errors.New("Scheduler needs verified managed admission before Node.js maintenance")
	}
	return scheduler.NodeMaintenanceReady()
}

// Inventory every Fluxo-owned scheduled job, including globals and records
// without a site. Only the exact managed Scheduler contract participates in
// execution-time admission; an arbitrary wrapper can launch Node later.
func inspectCronInventory(ctx context.Context, admission func(context.Context, int, scheduler.Entry) error) ([]string, error) {
	reasons, _, err := inspectCronInventoryDetailed(ctx, admission, maintenancetask.Inspect)
	return reasons, err
}

func inspectCronInventoryDetailed(ctx context.Context, admission func(context.Context, int, scheduler.Entry) error, taskAdmission func(context.Context, maintenancetask.Contract, string) (maintenancetask.Receipt, error)) ([]string, []maintenancetask.Receipt, error) {
	reasons := []string{}
	var tasks []maintenancetask.Receipt
	var dbPath string
	if err := database.DB.QueryRowContext(ctx, "SELECT file FROM pragma_database_list WHERE name='main'").Scan(&dbPath); err != nil {
		return reasons, tasks, err
	}
	rows, err := database.DB.QueryContext(ctx, `SELECT c.id,c.site_id,COALESCE(c.name,''),c.expression,c.command,c.user,COALESCE(s.path,''),COALESCE(s.domain,''),COALESCE(s.deployment_strategy,''),COALESCE(s.app_type,''),COALESCE(s.app_directory,'.') FROM crons c LEFT JOIN sites s ON s.id=c.site_id ORDER BY c.id`)
	if err != nil {
		return reasons, tasks, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, siteID int
		var name, expression, command, user, dir, domain, strategy, appType, appDir string
		if err = rows.Scan(&id, &siteID, &name, &expression, &command, &user, &dir, &domain, &strategy, &appType, &appDir); err != nil {
			return reasons, tasks, err
		}
		if entry, ok := scheduler.QualifySite(id, siteID, dir, strategy, appType, expression, command, user); ok {
			if err := admission(ctx, id, entry); err != nil {
				reasons = append(reasons, fmt.Sprintf("Scheduled task %s: %v", site.ScheduledTaskLabel(name, domain, siteID), err))
			}
			continue
		}
		if c, ok := maintenancetask.QualifySite(id, siteID, dir, strategy, appType, appDir, expression, command, user); ok {
			receipt, e := taskAdmission(ctx, c, dbPath)
			if e != nil {
				reasons = append(reasons, fmt.Sprintf("Scheduled task %s: %v", site.ScheduledTaskLabel(name, domain, siteID), e))
			} else {
				receipt.Name = name
				receipt.Domain = domain
				tasks = append(tasks, receipt)
			}
			continue
		}
		reasons = append(reasons, fmt.Sprintf("Scheduled task %s requires manual Node.js maintenance", site.ScheduledTaskLabel(name, domain, siteID)))
	}
	return reasons, tasks, rows.Err()
}

func inspectConsumer(ctx context.Context, u Unit, roots []string, original *Impact) (Unit, error) {
	return inspectConsumerAt(ctx, u, officialExecutables(roots), original)
}
func inspectConsumerAt(ctx context.Context, u Unit, executables []nodeExecutable, original *Impact) (Unit, error) {
	if original != nil {
		var saved *Unit
		for i := range original.Units {
			if original.Units[i].ID == u.ID && original.Units[i].Name == u.Name {
				saved = &original.Units[i]
				break
			}
		}
		if saved == nil {
			return u, errors.New("Application is not part of this maintenance generation")
		}
		if u.Bun == nil && (saved.Bun != nil || saved.BunOnly || hasBunProcess(u)) {
			var err error
			u.Bun, err = inspectManagedBun(ctx)
			if err != nil {
				return u, err
			}
		}
		if saved.Bun != nil && (u.Bun == nil || *saved.Bun != *u.Bun) {
			return u, errors.New("Bun executable changed since the recorded coordination")
		}
		_, _, err := runtimeProcessesAt(u, executables...)
		if err != nil {
			return u, err
		}
		// Known Node children are drained with the complete app cgroup.
		// A missing listener is recoverable. An existing foreign listener is not:
		// recovery must never stop or adopt another application's port owner.
		present, err := inspectListenerOwnership(ctx, u)
		if err != nil {
			return u, err
		}
		u.ListenerPresent = &present
		u.Active, u.BunOnly = saved.Active, saved.BunOnly
		return u, nil
	}
	if u.Active {
		if u.Bun == nil && hasBunProcess(u) {
			var err error
			u.Bun, err = inspectManagedBun(ctx)
			if err != nil {
				return u, err
			}
		}
		node, bun, err := runtimeProcessesAt(u, executables...)
		if err != nil {
			return u, err
		}
		if node == 0 && bun == 0 {
			return u, errors.New("Cannot identify the serving runtime")
		}
		u.BunOnly = node == 0 && bun > 0
		if len(executables) == 0 {
			return u, errors.New("No reviewed Node.js executable")
		}
		if err = verifyListenerAt(ctx, u, executables[0], !u.BunOnly); err != nil {
			return u, err
		}
	}
	return u, nil
}

func runtimeProcesses(u Unit, roots ...string) (int, int, error) {
	return runtimeProcessesAt(u, officialExecutables(roots)...)
}
func runtimeProcessesAt(u Unit, executables ...nodeExecutable) (int, int, error) {
	infos := []os.FileInfo{}
	for _, executable := range executables {
		info, err := executable.info()
		if err != nil {
			return 0, 0, err
		}
		infos = append(infos, info)
	}
	nodes, buns := 0, 0
	for pid, key := range u.PIDs {
		exe := fmt.Sprintf("/proc/%d/exe", pid)
		target, e := os.Readlink(exe)
		if e != nil {
			return 0, 0, e
		}
		name := filepath.Base(strings.TrimSuffix(target, " (deleted)"))
		if name == "node" || name == "nodejs" {
			actual, e := os.Stat(exe)
			matched := false
			for i, info := range infos {
				if e == nil && target == executables[i].Path && os.SameFile(actual, info) {
					matched = true
				}
			}
			if !matched {
				return 0, 0, errors.New("Application uses a different Node.js executable")
			}
			nodes++
		}
		if name == "bun" {
			if u.Bun == nil || u.Bun.Path != managedBunPath {
				return 0, 0, errors.New("Application uses an unreviewed Bun executable")
			}
			actual, e := os.Stat(exe)
			managed, mErr := os.Stat(u.Bun.Path)
			if e != nil || mErr != nil || !os.SameFile(actual, managed) {
				return 0, 0, errors.New("Application uses a different Bun executable")
			}
			buns++
		}
		now, e := processKey(pid)
		if e != nil {
			return 0, 0, e
		}
		if now != key {
			return 0, 0, errors.New("Application process changed during inspection")
		}
	}
	return nodes, buns, nil
}
func verifyListener(ctx context.Context, u Unit, root string, requireNode bool) error {
	return verifyListenerAt(ctx, u, officialExecutable(root), requireNode)
}
func verifyListenerAt(ctx context.Context, u Unit, executable nodeExecutable, requireNode bool) error {
	n, bun, err := runtimeProcessesAt(u, executable)
	if err != nil {
		return err
	}
	if requireNode && n == 0 {
		return errors.New("Application has not adopted the selected Node.js executable")
	}
	if !requireNode && bun == 0 {
		return errors.New("Application has not adopted its reviewed Bun executable")
	}
	if u.GoSSR != nil {
		return verifyGoSSRAt(ctx, u, executable)
	}
	present, err := inspectListenerOwnership(ctx, u)
	if err != nil {
		return err
	}
	if !present {
		return errors.New("Application has no listener on its assigned port")
	}
	c, err := (&net.Dialer{Timeout: time.Second}).DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(u.Port)))
	if err != nil {
		return err
	}
	return c.Close()
}

func inspectListenerOwnership(ctx context.Context, u Unit) (bool, error) {
	return inspectListenerOwnershipAt(ctx, u, "/proc")
}

func inspectListenerOwnershipAt(ctx context.Context, u Unit, procRoot string) (bool, error) {
	inodes := map[string]bool{}
	for _, file := range []string{filepath.Join(procRoot, "net/tcp"), filepath.Join(procRoot, "net/tcp6")} {
		b, err := os.ReadFile(file)
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) < 10 || f[3] != "0A" {
				continue
			}
			_, hex, ok := strings.Cut(f[1], ":")
			port, e := strconv.ParseInt(hex, 16, 32)
			if ok && e == nil && int(port) == u.Port {
				inodes[f[9]] = true
			}
		}
	}
	if len(inodes) == 0 {
		return false, nil
	}
	owned := map[string]bool{}
	processes, err := os.ReadDir(procRoot)
	if err != nil {
		return false, err
	}
	count := 0
	for _, p := range processes {
		if err = ctx.Err(); err != nil {
			return false, err
		}
		pid, e := strconv.Atoi(p.Name())
		if e != nil {
			continue
		}
		fds, e := os.ReadDir(filepath.Join(procRoot, p.Name(), "fd"))
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return false, e
		}
		for _, fd := range fds {
			count++
			if count > 131072 {
				return false, errors.New("Listener inspection exceeded its process limit")
			}
			link, e := os.Readlink(filepath.Join(procRoot, p.Name(), "fd", fd.Name()))
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return false, e
			}
			if !strings.HasPrefix(link, "socket:[") {
				continue
			}
			inode := strings.TrimSuffix(strings.TrimPrefix(link, "socket:["), "]")
			if !inodes[inode] {
				continue
			}
			key, e := processKey(pid)
			if e != nil || u.PIDs[pid] != key {
				return false, errors.New("Assigned application port is owned outside its managed cgroup")
			}
			owned[inode] = true
		}
	}
	if len(owned) != len(inodes) {
		return false, errors.New("Cannot prove ownership of the application listener")
	}
	return true, nil
}
func sameConsumers(a, b Impact) bool {
	return consumerDifference(a, b) == ""
}

func consumerDifference(a, b Impact) string {
	if len(a.BlockedReasons) > 0 {
		if reason := strings.TrimSpace(a.BlockedReasons[0]); reason != "" {
			return reason
		}
		return "An application or scheduled job did not pass the maintenance checks"
	}
	if len(a.ScheduledTasks) != len(b.ScheduledTasks) {
		return "The list of managed scheduled jobs changed"
	}
	for i := range a.ScheduledTasks {
		x, y := a.ScheduledTasks[i], b.ScheduledTasks[i]
		// Certificate notices describe renewal status. The guarded execution
		// contract, registration identity, helper and profile still must match.
		x.Notice, y.Notice = "", ""
		if x != y {
			return fmt.Sprintf("Scheduled job %s changed", site.ScheduledTaskLabel(y.Name, y.Domain, y.Contract.SiteID))
		}
	}
	if a.PHPPolicy != b.PHPPolicy {
		return "The rules for coordinating PHP background processes changed"
	}
	if len(a.PHP) != len(b.PHP) {
		return "The list of PHP background processes changed"
	}
	for i, reviewed := range b.PHP {
		if !phpupdate.SameMaintenanceConsumers(a.PHP[i:i+1], b.PHP[i:i+1]) {
			return fmt.Sprintf("Settings for PHP background process %s changed", site.MaintenanceLabel(reviewed.Consumer.Name, reviewed.Domain))
		}
	}
	if digest(a.Sites) != digest(b.Sites) {
		return "The site list or an application's runtime settings changed"
	}
	if len(a.Units) != len(b.Units) {
		return "The list of Node.js applications or Laravel Go SSR services changed"
	}
	for i := range a.Units {
		x, y := a.Units[i], b.Units[i]
		x.Active, y.Active = false, false
		x.MainPID, y.MainPID = 0, 0
		x.PIDs, y.PIDs = nil, nil
		x.BunOnly, y.BunOnly = false, false
		x.State, y.State, x.SubState, y.SubState = "", "", "", ""
		x.ListenerPresent, y.ListenerPresent = nil, nil
		if x.GoSSR != nil && y.GoSSR != nil {
			// Both pinned launchers are authenticated during observation. The
			// site, release and loopback listener stay fixed across a switch.
			x.Command, y.Command, x.Definition, y.Definition = "", "", "", ""
		}
		if digest(x) != digest(y) {
			return fmt.Sprintf("Settings for %s changed", nodeServiceLabel(y))
		}
	}
	return ""
}

func nodeServiceLabel(u Unit) string {
	if u.GoSSR != nil {
		return "the Laravel Go SSR service on " + u.Domain
	}
	return "the Node.js application on " + u.Domain
}

// Older immutable generations have no Bun receipt. Fresh recovery can add that
// evidence, but cannot change their service contract or original state intent.
func sameOriginalConsumers(a, b Impact) bool {
	// Scheduled jobs have no retained running/stopped intent. Each recovery review
	// approves their current guarded contracts without rewriting the original plan.
	a.ScheduledTasks, b.ScheduledTasks = nil, nil
	if b.PHPPolicy > 0 {
		if a.PHPPolicy != b.PHPPolicy || !samePHPIntent(a.PHP, b.PHP) {
			return false
		}
	} else {
		a.PHP, b.PHP = nil, nil
		a.PHPPolicy, b.PHPPolicy = 0, 0
	}
	if len(a.Units) != len(b.Units) {
		return false
	}
	for i := range a.Units {
		if a.Units[i].Active != b.Units[i].Active || a.Units[i].BunOnly != b.Units[i].BunOnly {
			return false
		}
	}
	a.Units = append([]Unit(nil), a.Units...)
	b.Units = append([]Unit(nil), b.Units...)
	for i := range a.Units {
		a.Units[i].Bun = nil
	}
	for i := range b.Units {
		b.Units[i].Bun = nil
	}
	return sameConsumers(a, b)
}
