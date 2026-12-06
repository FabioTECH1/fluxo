package cron

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fluxo/internal/database"
	"fluxo/internal/safeinput"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/processlog"
	"fluxo/internal/services/scheduler"
)

var ErrRustSchedulerOwned = errors.New("use the site's Rust Scheduler control for this job")

// GuardGenericMutation checks both the SQL reservation and its generated or
// retained contract. Display names grant no authority.
func GuardGenericMutation(ctx context.Context, cronID int) error {
	var owned bool
	err := database.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM rust_site_schedulers WHERE cron_id=?)", cronID).Scan(&owned)
	if err != nil {
		return err
	}
	if owned {
		return ErrRustSchedulerOwned
	}
	var directory, command string
	err = database.DB.QueryRowContext(ctx, `SELECT s.path,c.command FROM crons c JOIN sites s ON s.id=c.site_id
		WHERE c.id=? AND s.app_type=? AND c.expression='* * * * *' AND c.user='fluxo'`, cronID, laravelrust.AppType).Scan(&directory, &command)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err == nil && command == laravelrust.SchedulerCommand(directory) {
		return ErrRustSchedulerOwned
	}
	ids, err := maintenancetask.RustSchedulerRegistrations(ctx, cronID, 0)
	if err != nil {
		return err
	}
	if len(ids) != 0 {
		return ErrRustSchedulerOwned
	}
	return nil
}

// Create writes a cron file to /etc/cron.d for the given cron job.
func Create(cronID int, workingDirectory, expression, command, cronUser string, siteIDs ...int) error {
	ctx := context.Background()
	release, err := packages.Lifecycle(ctx, true)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := reserveMutation(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := GuardGenericMutation(ctx, cronID); err != nil {
		return err
	}
	if cronID <= 0 {
		return errors.New("Invalid scheduled-job identity")
	}
	path := filepath.Join("/etc/cron.d", fmt.Sprintf("fluxo-cron-%d", cronID))

	if cronUser == "" {
		cronUser = "fluxo"
	}
	if !safeinput.ValidateCronUser(cronUser, true) {
		return fmt.Errorf("invalid cron user: %s", cronUser)
	}
	if safeinput.HasControlChars(expression) || safeinput.HasControlChars(command) || safeinput.HasControlChars(cronUser) {
		return fmt.Errorf("invalid cron fields")
	}
	if !safeinput.ValidateCronExpression(expression) {
		return fmt.Errorf("invalid cron expression")
	}

	var cdPrefix string
	if workingDirectory != "" {
		workingDirectory = filepath.Clean(workingDirectory)
		if !filepath.IsAbs(workingDirectory) || !strings.HasPrefix(workingDirectory, "/home/fluxo/") || safeinput.HasControlChars(workingDirectory) {
			return fmt.Errorf("invalid cron working directory")
		}
		cdPrefix = fmt.Sprintf("cd %s && ", workingDirectory)
	}

	escapedCommand := strings.ReplaceAll(command, "\r", " ")
	escapedCommand = strings.ReplaceAll(escapedCommand, "\n", " ")
	var entry scheduler.Entry
	var isScheduler bool
	if len(siteIDs) == 1 {
		var err error
		entry, isScheduler, err = qualifyScheduler(context.Background(), database.DB, cronID, siteIDs[0], workingDirectory, expression, command, cronUser)
		if err != nil {
			return err
		}
	}
	logPath := filepath.Join("/var/log/fluxo", fmt.Sprintf("cron-%d.log", cronID))
	if err := processlog.Prepare(logPath, cronUser); err != nil {
		return err
	}
	content := fmt.Sprintf("# Fluxo Cron ID: %d\n%s %s %s%s >> %s 2>&1\n", cronID, expression, cronUser, cdPrefix, escapedCommand, logPath)

	if isScheduler {
		err := scheduler.Materialize(context.Background(), entry, content, true)
		if !errors.Is(err, scheduler.ErrUnsupportedHost) {
			return err
		}
		// Older hosts retain their functioning plain cron. PHP maintenance
		// continues to require a manual Scheduler plan on those hosts.
	}
	siteID := 0
	if len(siteIDs) == 1 {
		siteID = siteIDs[0]
	}
	if managed, err := CreateManagedTask(context.Background(), cronID, siteID, workingDirectory, expression, command, cronUser); managed || err != nil {
		return err
	}
	if err := scheduler.Disable(context.Background(), cronID); err != nil {
		return err
	}
	if err := writeCronConfig(path, content); err != nil {
		return fmt.Errorf("failed to write cron file: %w", err)
	}
	return nil
}

func writeCronConfig(path, content string) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".fluxo-cron-*.tmp")
	if err != nil {
		return err
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0644); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.WriteString(content); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

// Delete removes the cron file for the given cron ID.
func Delete(cronID int) error {
	ctx := context.Background()
	release, err := packages.Lifecycle(ctx, true)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := reserveMutation(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := GuardGenericMutation(ctx, cronID); err != nil {
		return err
	}
	if managed, err := maintenancetask.Registered(context.Background(), cronID); err != nil {
		return err
	} else if managed {
		return maintenancetask.Retire(context.Background(), cronID)
	}

	if raw, err := os.ReadFile(scheduler.CronPath(cronID)); err == nil {
		if err = scheduler.RetireLegacy(context.Background(), string(raw)); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := scheduler.Disable(context.Background(), cronID); err != nil {
		return err
	}
	path := filepath.Join("/etc/cron.d", fmt.Sprintf("fluxo-cron-%d", cronID))
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}
