package scheduler

import "errors"

// InstallerFailureCause is for display only. It grants no retry or admission.
func InstallerFailureCause(err error) string {
	if UbuntuPackageEvidencePending(err) {
		return "ubuntu_evidence"
	}
	if InstallerLaunchPending(err) || InstallerCronDrainPending(err) {
		return "scheduler_wait"
	}
	for e := err; e != nil; e = errors.Unwrap(e) {
		if _, ok := e.(*staleCronDaemonMapping); ok {
			return "scheduler_library"
		}
		if d, ok := e.(*diagnosticError); ok {
			switch d.code {
			case "waiting_for_loader_epoch", "waiting_for_reload":
				return "scheduler_ack"
			case "backend_inactive":
				return "scheduler_inactive"
			case "backend_missing":
				return "scheduler_missing"
			case "backend_ambiguous":
				return "scheduler_ambiguous"
			case "backend_identity_changed", "waiting_for_backend_binding", "backend_unqualified", "backend_unknown":
				return "scheduler_backend"
			case "legacy_origin_unproven", "panel_proof_required":
				return "scheduler_history"
			}
		}
	}
	return ""
}
