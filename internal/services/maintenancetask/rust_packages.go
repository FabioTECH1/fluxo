package maintenancetask

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// RequireRustPackageCustody checks retained cleanup ingress while the caller
// holds the host package lease. Only a positively known helper shares the Rust
// custody fence. Older immutable helpers remain installed and usable through
// the existing maintenance contract after the optional Rust operation refuses.
func RequireRustPackageCustody(ctx context.Context) error {
	empty, err := absent()
	if err != nil || empty {
		return err
	}
	unlock, err := gate(ctx, false)
	if err != nil {
		return err
	}
	defer unlock()
	j, err := read()
	if err != nil {
		return err
	}
	return checkCleanupCustody(j, runningCleanupDigest, verifyRetainedHelper)
}

func checkCleanupCustody(j journal, current func() (string, error), verify func(registration) error) error {
	var digest string
	checked := make(map[string]bool)
	for _, task := range j.Entries {
		if !task.Enabled || task.Contract.Kind != PackageCleanup {
			continue
		}
		if digest == "" {
			var err error
			digest, err = current()
			if err != nil {
				return err
			}
		}
		if task.Helper != filepath.Join(stateRoot, "helpers", digest) || task.RefreshFrom != nil {
			return fmt.Errorf("enabled package-cleanup job %d needs the installed helper's Rust custody support; review and refresh its retained helper through execution-compatibility before installing linker packages", task.Contract.ID)
		}
		if !checked[task.Helper] {
			if err := verify(task); err != nil {
				return err
			}
			checked[task.Helper] = true
		}
	}
	return nil
}

func runningCleanupDigest() (string, error) {
	image, err := os.Open("/proc/self/exe")
	if err != nil {
		return "", err
	}
	defer image.Close()
	const limit = 128 << 20
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(image, limit+1))
	if err != nil || n == 0 || n > limit {
		return "", errors.New("could not identify installed Rust package custody support within its byte limit")
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
