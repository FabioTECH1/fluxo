package laravelgoruntime

import (
	"context"
	"errors"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
)

// Reconfiguration starts only after the old worker and every Rust sibling have
// passed their normal ownership checks. Failed changes restore the exact old
// generated unit; ambiguous interrupted writes remain visible for recovery.
func reconfigureWorkerRole(ctx context.Context, siteID int, config Site, id int, previous, wanted, status string, active bool) (int, bool, error) {
	if _, _, err := ParseWorkerCommand(config, previous); err != nil {
		return 0, false, err
	}
	if active {
		if err := stopRole(ctx, id); err != nil {
			return 0, false, err
		}
	}
	directory := config.Path
	if config.AppType == laravelrust.AppType {
		directory = config.ArtifactPath()
	}
	restore := func(original error) (int, bool, error) {
		recovery, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_, sqlErr := database.DB.ExecContext(recovery, "UPDATE daemons SET command=?,status=? WHERE id=? AND site_id=?", previous, status, id, siteID)
		unitErr := generateRoleUnit(id, previous, directory, "fluxo", 1, 60, "SIGTERM")
		reloadErr := reloadRoleUnits(recovery)
		var startErr error
		if active && errors.Join(sqlErr, unitErr, reloadErr) == nil {
			startErr = startStoppedRole(recovery, id)
		}
		return 0, false, errors.Join(original, sqlErr, unitErr, reloadErr, startErr)
	}
	nextStatus := status
	if _, err := database.DB.ExecContext(ctx, "UPDATE daemons SET command=?,status=? WHERE id=? AND site_id=?", wanted, nextStatus, id, siteID); err != nil {
		return restore(err)
	}
	if err := generateRoleUnit(id, wanted, directory, "fluxo", 1, 60, "SIGTERM"); err != nil {
		return restore(err)
	}
	if err := reloadRoleUnits(ctx); err != nil {
		return restore(err)
	}
	return id, false, nil
}

// Generic Go controls cannot restart a stale explicit queue driver. The shared
// application restart refreshes the generated worker after an environment edit.
func CheckGoRoleUnit(ctx context.Context, siteID, id int, kind string) error {
	config, err := Load(siteID)
	if err != nil {
		return err
	}
	if config.AppType != laravelgo.AppType {
		return errors.New("Go service has the wrong site owner")
	}
	if err := checkGoSSR(ctx, siteID, config); err != nil {
		return err
	}
	if kind != laravelgo.QueueKind {
		return nil
	}
	var command string
	if err := database.DB.QueryRowContext(ctx, "SELECT command FROM daemons WHERE id=? AND site_id=? AND managed_kind=?", id, siteID, kind).Scan(&command); err != nil {
		return err
	}
	if _, _, err := ParseWorkerCommand(config, command); err != nil {
		return err
	}
	connection, err := readQueueConnection(config)
	if err != nil {
		return err
	}
	settings, err := LoadQueueSettings(siteID)
	if err != nil {
		return err
	}
	wanted, err := WorkerCommand(config, connection, settings)
	if err != nil {
		return err
	}
	if command != wanted {
		return errors.New("queue settings changed; use Restart application to reload the app and its worker together")
	}
	return nil
}
