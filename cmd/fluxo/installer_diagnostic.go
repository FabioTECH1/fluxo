package main

import (
	"fluxo/internal/installdiag"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/scheduler"
)

func reportInstallerFailure(err error, step, cause string) {
	if c := scheduler.InstallerFailureCause(err); c != "" {
		cause = c
	} else if maintenancetask.InstallerTaskDrainPending(err) {
		cause = "scheduler_wait"
	}
	installdiag.Notify(err, step, cause)
}
