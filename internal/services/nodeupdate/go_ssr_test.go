package nodeupdate

import (
	"strings"
	"testing"

	"fluxo/internal/services/daemon"
)

func TestGoSSRChangeRequiresTheHeldAndDrainedExactService(t *testing.T) {
	u := Unit{ID: 17, Name: "fluxo-daemon-17.service", Directory: "/home/fluxo/go.test/.fluxo-go/current", Port: 14500, GoSSR: &GoSSRBinding{Host: "::1"}}
	before := nodeExecutable{Path: "/opt/fluxo/node/v22.23.5/bin/node"}
	after := nodeExecutable{Path: "/opt/fluxo/node/v22.24.0/bin/node"}
	beforeCommand, err := goSSRCommandAt(u, before)
	if err != nil {
		t.Fatal(err)
	}
	afterCommand, err := goSSRCommandAt(u, after)
	if err != nil {
		t.Fatal(err)
	}
	const path, generation = "/etc/systemd/system/fluxo-daemon-17.service", "test-generation"
	argv := func(command string) string { return "{ path=/usr/bin/env ; argv[]=" + command + " ; pid=0 }" }
	for _, tc := range []struct {
		name, disk, loaded, drop, reload, state string
		pids                                    map[int]string
		recover, allowed                        bool
	}{
		{"unchanged", beforeCommand, beforeCommand, "", "no", "active", nil, false, true},
		{"approved file before SQL and reload", afterCommand, beforeCommand, barrierPath(u), "yes", "inactive", nil, true, true},
		{"approved file loaded after reboot", afterCommand, afterCommand, barrierPath(u), "no", "inactive", nil, true, true},
		{"unheld apparent transition", afterCommand, beforeCommand, "", "yes", "inactive", nil, true, false},
		{"residual process", afterCommand, beforeCommand, barrierPath(u), "yes", "inactive", map[int]string{17: "live"}, true, false},
		{"active service changed", afterCommand, beforeCommand, barrierPath(u), "yes", "active", nil, true, false},
		{"foreign loaded command", afterCommand, afterCommand + " --extra", barrierPath(u), "yes", "inactive", nil, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u.Command = tc.disk
			p := map[string]string{"FragmentPath": path, "ExecStart": argv(tc.loaded), "DropInPaths": tc.drop, "NeedDaemonReload": tc.reload, "ActiveState": tc.state, "MainPID": "0"}
			alternatives := []string{beforeCommand, afterCommand}
			err := checkGoSSREffectiveUnit(u, path, beforeCommand, generation, tc.recover, p, tc.pids, alternatives)
			if (err == nil) != tc.allowed {
				t.Fatalf("SSR service decision = %v", err)
			}
		})
	}
	u.Command = beforeCommand
	canonical := daemon.LaravelServiceDefinition(u.ID, afterCommand, u.Directory)
	if observed, err := matchGoSSRDefinition(u, canonical, []string{afterCommand}); err != nil || observed != afterCommand {
		t.Fatal("held exact alternate did not match", err)
	}
	if _, err := matchGoSSRDefinition(u, canonical+"ExecStartPre=/usr/bin/false\n", []string{afterCommand}); err == nil {
		t.Fatal("modified unit was accepted")
	}
	if !strings.Contains(afterCommand, "FLUXO_GO_SSR_HOST=::1") {
		t.Fatal("IPv6 loopback listener was lost")
	}
}
