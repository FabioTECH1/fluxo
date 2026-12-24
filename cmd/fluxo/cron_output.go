package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"fluxo/internal/services/scheduler"
	"golang.org/x/sys/unix"
)

// Cron mails any terminal output, even from a receipt that runs every minute.
// This check only selects the diagnostic destination. Receipt authentication,
// dispatch admission and exit status are unchanged.
func reportCommandError(args []string, err error) {
	if len(args) > 0 && os.Geteuid() == 0 && internalCronCommand(args[0]) {
		group, readErr := os.ReadFile("/proc/self/cgroup")
		if readErr == nil && cronServiceGroup(string(group)) {
			logCronFailure(cronFailureMessage(args, err))
			return
		}
	}
	fmt.Fprintln(os.Stderr, err)
}

func internalCronCommand(command string) bool {
	switch command {
	case "system-task-receipt", "scheduler-dispatch", "scheduler-migration":
		return true
	}
	return false
}

func cronServiceGroup(group string) bool {
	switch strings.TrimSpace(group) {
	case "0::/system.slice/cron.service", "0::/system.slice/cronie.service":
		return true
	}
	return false
}

// Only fixed reasons and a numeric job ID belong in the journal. Never copy
// command arguments, receipt nonces, arbitrary subprocess errors or job output.
func cronFailureMessage(args []string, err error) string {
	label := args[0]
	if len(args) > 1 && label != "scheduler-migration" {
		if id, e := strconv.Atoi(args[1]); e == nil && id > 0 {
			label += " job " + strconv.Itoa(id)
		}
	}
	reason := "check scheduled job status and the Fluxo service log"
	switch {
	case errors.Is(err, scheduler.ErrLoaderPolicyChanged):
		reason = "cron policy changed, waiting for revalidation"
	case errors.Is(err, context.DeadlineExceeded):
		reason = "timed out waiting for scheduled job coordination"
	case errors.Is(err, os.ErrPermission):
		reason = "permission denied"
	case errors.Is(err, os.ErrNotExist):
		reason = "required file missing"
	case strings.HasPrefix(err.Error(), "execution compatibility refused before initialization:"):
		reason = "execution compatibility check failed"
	default:
		switch err.Error() {
		case "System-task receipt does not match its registration", "Unknown Scheduler receipt", "Unknown Scheduler migration receipt", "stale or unpublished current loader epoch receipt":
			reason = "receipt does not match an active registration"
		case "System-task cron trigger was changed", "current loader trigger changed", "Scheduler deletion receipt trigger changed":
			reason = "scheduled job configuration changed"
		case "current loader provider generation changed; reconcile before acknowledging":
			reason = "cron service changed, waiting for reconciliation"
		case "Scheduler dispatch is held for installer upgrade", "Scheduler is not enabled":
			reason = err.Error()
		}
	}
	return label + " failed: " + reason
}

// One nonblocking datagram. A full or unavailable journal must not hold a
// cron worker open or turn a logging failure into another stream of mail.
func logCronFailure(message string) {
	fd, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC|unix.SOCK_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer unix.Close(fd)
	record := "SYSLOG_IDENTIFIER=fluxo-cron\nPRIORITY=3\nMESSAGE=" + message + "\n"
	if unix.Sendto(fd, []byte(record), 0, &unix.SockaddrUnix{Name: "/run/systemd/journal/socket"}) != nil {
		_ = unix.Sendto(fd, []byte("<27>fluxo-cron: "+message), 0, &unix.SockaddrUnix{Name: "/dev/log"})
	}
}
