package packages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
)

const RustPackageUnit = "fluxo-rust-packages.service"
const RustPackageGroup = "/system.slice/" + RustPackageUnit
const RustPackageHold = "/var/lib/fluxo/rust-package-custody.json"

type rustDomainKey struct{}

type rustDomainAdmission struct {
	operation string
	recovery  bool
}

// RustPackageWorkerContext is usable only by the fixed supervised worker.
// The caller also verifies the unit's exec contract and durable generation.
func RustPackageWorkerContext(ctx context.Context, operation string) (context.Context, error) {
	id, err := uuid.Parse(operation)
	if err != nil || id.String() != operation || os.Geteuid() != 0 {
		return nil, errors.New("invalid Rust package worker scope")
	}
	group, err := os.ReadFile("/proc/self/cgroup")
	if err != nil || string(group) != "0::"+RustPackageGroup+"\n" {
		return nil, errors.New("Rust package worker is outside its supervised execution domain")
	}
	return context.WithValue(ctx, rustDomainKey{}, rustDomainAdmission{operation: operation}), nil
}

// RustPackageRecoveryContext still refuses every live worker domain. It is
// used by recovery to take maintenance locks and settle an existing hold from
// positive package outcome evidence.
func RustPackageRecoveryContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, rustDomainKey{}, rustDomainAdmission{recovery: true})
}

func RustPackageDomainPresent() (bool, error) {
	dir := "/sys/fs/cgroup" + RustPackageGroup
	raw, err := os.ReadFile(dir + "/cgroup.events")
	if errors.Is(err, os.ErrNotExist) {
		// A directory without readable cgroup events is unknown, not idle.
		_, statErr := os.Lstat(dir)
		if errors.Is(statErr, os.ErrNotExist) {
			for _, unit := range []string{"/run/systemd/transient/", "/run/systemd/system/", "/etc/systemd/system/"} {
				if _, err := os.Lstat(unit + RustPackageUnit); !errors.Is(err, os.ErrNotExist) {
					return true, err
				}
			}
			return false, nil
		}
		return true, errors.New("Rust package execution domain could not be inspected")
	}
	if err != nil {
		return true, err
	}
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "populated 1" || line == "populated 0" {
			// An empty but present group may still have a deactivating unit.
			return true, nil
		}
	}
	return true, errors.New("Rust package execution domain has no population evidence")
}

func rustPackageAdmission(ctx context.Context) error {
	admission, _ := ctx.Value(rustDomainKey{}).(rustDomainAdmission)
	if admission.operation == "" {
		present, err := RustPackageDomainPresent()
		if err != nil || present {
			return errors.Join(errors.New("Rust package worker still owns its execution domain"), err)
		}
	}
	if admission.recovery {
		return nil
	}
	if _, err := os.Lstat(RustPackageHold); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("Rust package custody requires reconciliation (%s)", RustPackageHold)
	}
	return nil
}
