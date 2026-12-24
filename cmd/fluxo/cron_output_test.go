package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"fluxo/internal/services/scheduler"
)

func TestCronOutputOnlyForUnredirectedInternalCommands(t *testing.T) {
	for _, cmd := range []string{"scheduler-dispatch", "scheduler-migration", "system-task-receipt"} {
		if !internalCronCommand(cmd) {
			t.Errorf("missed %s", cmd)
		}
	}
	for _, cmd := range []string{"system-task-dispatch", "scheduler-execute", "system-task-application", "system-task-execute", "scheduler-loader", "scheduler-dispatch-extra", ""} {
		if internalCronCommand(cmd) {
			t.Errorf("unexpected routing %s", cmd)
		}
	}
	for _, group := range []string{"0::/system.slice/cron.service\n", "0::/system.slice/cronie.service"} {
		if !cronServiceGroup(group) {
			t.Errorf("missed %q", group)
		}
	}
	for _, group := range []string{"", "0::/user.slice/session-42.scope", "0::/system.slice/cronie.service.other", "0::/system.slice/fluxo.service", "0::/system.slice/cron.service/child"} {
		if cronServiceGroup(group) {
			t.Errorf("unexpected routing %q", group)
		}
	}
}

func TestCronFailureMessageKeepsOnlyFixedReasonsAndJobIDs(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want string
	}{
		{errors.New("System-task receipt does not match its registration"), "receipt does not match"},
		{errors.New("current loader trigger changed"), "configuration changed"},
		{fmt.Errorf("private: %w", scheduler.ErrLoaderPolicyChanged), "policy changed"},
		{context.DeadlineExceeded, "timed out"},
		{errors.New("execution compatibility refused before initialization: private"), "compatibility check failed"},
		{errors.New("private\nPRIORITY=0"), "check scheduled job status"},
	} {
		got := cronFailureMessage([]string{"system-task-receipt", "42", "private"}, tc.err)
		if !strings.HasPrefix(got, "system-task-receipt job 42 failed: ") || !strings.Contains(got, tc.want) || strings.Contains(got, "private") || strings.Contains(got, "\n") {
			t.Errorf("unexpected journal message %q", got)
		}
	}
	for _, args := range [][]string{{"scheduler-dispatch", "private", "private"}, {"scheduler-migration", "private", "private"}, {"system-task-receipt"}} {
		if got := cronFailureMessage(args, errors.New("private")); strings.Contains(got, "private") {
			t.Errorf("exposed an argument: %q", got)
		}
	}
}
