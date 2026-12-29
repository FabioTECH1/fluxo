package installdiag

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"testing"
)

func TestClassificationPreservesLocalErrorAndOnlyCarriesObservations(t *testing.T) {
	secret := errors.New("PRIVATE_CANARY /home/private dns_failed status 403")
	cases := []struct {
		err    error
		cause  string
		status int
	}{
		{secret, "download_failed", 0},
		{HTTP(secret, 403), "http_error", 403},
		{HTTP(secret, 200), "download_failed", 0},
		{&net.DNSError{Name: "PRIVATE_CANARY"}, "dns_failed", 0},
		{&net.OpError{Net: "tcp", Err: syscall.ECONNREFUSED}, "connection_failed", 0},
		{context.DeadlineExceeded, "timeout", 0},
		{At(context.DeadlineExceeded, "", "maintenance_wait"), "maintenance_wait", 0},
		{syscall.ENOSPC, "storage_full", 0},
		{syscall.EDQUOT, "storage_full", 0},
		{syscall.EROFS, "read_only", 0},
		{syscall.EACCES, "access_denied", 0},
		{errors.Join(syscall.EROFS, HTTP(secret, 403)), "download_failed", 0},
	}
	for _, tc := range cases {
		wrapped := At(At(tc.err, "bun", "download_failed"), "node_runtime", "runtime_setup")
		if !errors.Is(wrapped, tc.err) || wrapped.Error() != tc.err.Error() {
			t.Fatal("changed local failure")
		}
		step, cause, status := Classify(fmt.Errorf("PRIVATE_CANARY: %w", wrapped), "node_toolchain", "command_failed")
		if step != "bun" || cause != tc.cause || status != tc.status {
			t.Errorf("want %s/%d, got %s/%s/%d", tc.cause, tc.status, step, cause, status)
		}
	}
	if At(nil, "", "") != nil || HTTP(nil, 400) != nil {
		t.Fatal("modified successful result")
	}
}
