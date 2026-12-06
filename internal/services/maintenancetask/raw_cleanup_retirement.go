package maintenancetask

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"fluxo/internal/services/packages"
)

type rawCleanupRetirement struct {
	Boot     string   `json:"boot"`
	Contract Contract `json:"contract"`
	SHA256   string   `json:"sha256"`
}

const rawCleanupRetirementLimit = 16 << 10

func rawCleanupRetirementPath() string {
	return filepath.Join(filepath.Dir(stateRoot), "fluxo-raw-cleanup-retirement.json")
}

// RecordRawCleanupRetirement is called before a generic cron removal or
// replacement while the caller holds shared lifecycle admission. Guarded
// adoption has its own durable predecessor and genuine loader receipt.
func RecordRawCleanupRetirement(ctx context.Context, id int, content, replacement string) (bool, error) {
	contract, exact := generatedRawCleanup(id, content)
	if !exact || content == replacement {
		return false, nil
	}
	unlock, err := packages.Acquire(ctx)
	if err != nil {
		return false, err
	}
	defer unlock()
	verified, err := readRegular(cronPath(id), 1<<20)
	if err != nil || string(verified) != content {
		return false, errors.Join(errors.New("raw package-cleanup predecessor changed before retirement"), err)
	}
	path := rawCleanupRetirementPath()
	if err := trustedDatabaseDirectory(filepath.Dir(path)); err != nil {
		return false, err
	}
	if _, err := readRawCleanupRetirement(path); err != nil {
		return false, err
	}
	boot, err := bootID()
	if err != nil {
		return false, err
	}
	record := rawCleanupRetirement{Boot: boot, Contract: contract, SHA256: digest(verified)}
	data, err := json.Marshal(record)
	if err != nil {
		return false, err
	}
	if len(data) > rawCleanupRetirementLimit {
		return false, errors.New("raw package-cleanup predecessor exceeds its retirement evidence limit")
	}
	return true, atomicFile(path, data, 0600)
}

func generatedRawCleanup(id int, content string) (Contract, bool) {
	prefix := fmt.Sprintf("# Fluxo Cron ID: %d\n", id)
	suffix := fmt.Sprintf(" root %s >> /var/log/fluxo/cron-%d.log 2>&1\n", PackageCleanupCommand, id)
	line, ok := strings.CutPrefix(content, prefix)
	expression, ends := strings.CutSuffix(line, suffix)
	contract, qualified := Qualify(id, 0, expression, PackageCleanupCommand, "root")
	return contract, ok && ends && qualified && LegacyContent(contract) == content
}

func readRawCleanupRetirement(path string) (*rawCleanupRetirement, error) {
	data, err := readRegular(path, rawCleanupRetirementLimit)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeRawCleanupRetirement(data)
}

func decodeRawCleanupRetirement(data []byte) (*rawCleanupRetirement, error) {
	var record rawCleanupRetirement
	if err := json.Unmarshal(data, &record); err != nil {
		return nil, fmt.Errorf("cannot verify retained raw package-cleanup retirement: %w", err)
	}
	canonical, err := json.Marshal(record)
	prior := LegacyContent(record.Contract)
	contract, exact := generatedRawCleanup(record.Contract.ID, prior)
	if err != nil || !bytes.Equal(canonical, data) || !validOwnedIdentity(record.Boot) ||
		!exact || contract != record.Contract || digest([]byte(prior)) != record.SHA256 {
		return nil, errors.New("retained raw package-cleanup retirement does not match its predecessor")
	}
	return &record, nil
}

func verifyRawCleanupRetirement(record *rawCleanupRetirement, providerBoot string) error {
	if record == nil {
		return nil
	}
	if !validOwnedIdentity(providerBoot) || record.Boot == providerBoot {
		return errors.New("a removed or replaced raw package-cleanup job may still be queued by cron. Retry linker installation after a verified host reboot")
	}
	return nil
}
