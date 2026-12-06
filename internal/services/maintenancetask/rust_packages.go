package maintenancetask

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"fluxo/internal/services/scheduler"
	"golang.org/x/sys/unix"
)

// RequireRustPackageCustody checks retained cleanup ingress while the caller
// holds the host package lease. Only a positively known helper shares the Rust
// custody fence. Older immutable helpers remain installed and usable through
// the existing maintenance contract after the optional Rust operation refuses.
func RequireRustPackageCustody(ctx context.Context) error {
	const database = "/var/lib/fluxo/fluxo.db"
	if err := trustedDatabase(database); err != nil {
		return err
	}
	u := url.URL{Scheme: "file", Path: database}
	db, err := sql.Open("sqlite", u.String()+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return err
	}
	defer db.Close()
	empty, err := absent()
	if err != nil {
		return err
	}
	var j journal
	if !empty {
		unlock, err := gate(ctx, false)
		if err != nil {
			return err
		}
		defer unlock()
		j, err = read()
		if err != nil {
			return err
		}
	}
	if err := checkCleanupCustody(ctx, db, database, j, runningCleanupDigest, ready, verifyRetiredCleanup); err != nil {
		return err
	}
	if err := checkRawCleanupTriggers(ctx, filepath.Dir(cronPath(0)), readRegular); err != nil {
		return err
	}
	retired, err := readRawCleanupRetirement(rawCleanupRetirementPath())
	if err != nil {
		return err
	}
	// Check a qualified current provider even when no cleanup job remains.
	// A previously loaded raw trigger can already have started work.
	host, err := scheduler.QualifyCronBackend(ctx)
	if err != nil {
		return err
	}
	if err := verifyRawCleanupRetirement(retired, host.Boot); err != nil {
		return err
	}
	if err := scheduler.VerifyCronBackendEmpty(ctx, host); err != nil {
		return err
	}
	cleanup := journal{Invocations: make(map[string]invocation)}
	for key, run := range j.Invocations {
		if run.Registration.Contract.Kind == PackageCleanup {
			if run.Status == "started" {
				return errors.New("a package cleanup invocation still needs to settle before linker installation")
			}
			cleanup.Invocations[key] = run
		}
	}
	return settled(ctx, &cleanup)
}

func checkCleanupCustody(ctx context.Context, db *sql.DB, database string, j journal, current func() (string, error),
	verify, retired func(context.Context, registration) error,
) error {
	contracts, err := cleanupContracts(ctx, db)
	if err != nil {
		return err
	}
	for id, c := range contracts {
		r, exists := j.Entries[id]
		if !exists || r.Contract != c || r.Database != database {
			return fmt.Errorf("package-cleanup job %d has no exact guarded registration", id)
		}
	}
	var digest string
	for id, task := range j.Entries {
		if task.Contract.Kind != PackageCleanup {
			continue
		}
		if task.Database != database {
			return errors.New("retained package-cleanup registration names a different panel database")
		}
		if _, exists := contracts[id]; !exists {
			var found bool
			err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM crons WHERE id=?)", id).Scan(&found)
			if err != nil || found || task.Enabled {
				return errors.Join(fmt.Errorf("package-cleanup job %d and its retained registration disagree", id), err)
			}
		}
		if !task.Enabled {
			if err := retired(ctx, task); err != nil {
				return err
			}
			continue
		}
		if digest == "" {
			var err error
			digest, err = current()
			if err != nil {
				return err
			}
		}
		if task.Helper != filepath.Join(stateRoot, "helpers", digest) {
			return fmt.Errorf("enabled package-cleanup job %d needs the installed helper's Rust custody support. Review and refresh its retained helper through execution-compatibility before installing linker packages", id)
		}
		if !task.Published || !task.Received {
			return fmt.Errorf("package-cleanup job %d is waiting for its guarded trigger to be published and acknowledged", id)
		}
		if err := verify(ctx, task); err != nil {
			return err
		}
		if err := verifyRetainedHelperLineage(task); err != nil {
			return err
		}
	}
	return nil
}

func cleanupContracts(ctx context.Context, db *sql.DB) (map[int]Contract, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,site_id,expression,command,user FROM crons WHERE command=?", PackageCleanupCommand)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	contracts := make(map[int]Contract)
	for rows.Next() {
		var id, site int
		var expression, command, username string
		if err := rows.Scan(&id, &site, &expression, &command, &username); err != nil {
			return nil, err
		}
		contract, ok := Qualify(id, site, expression, command, username)
		if !ok || contract.Kind != PackageCleanup || len(contracts) >= 256 {
			return nil, errors.New("package-cleanup SQL inventory needs review before linker installation")
		}
		contracts[id] = contract
	}
	return contracts, rows.Err()
}

func verifyRetiredCleanup(_ context.Context, r registration) error {
	if err := validateRetiredRegistration(r); err != nil {
		return err
	}
	if err := verifyRetainedHelper(r); err != nil {
		return err
	}
	if err := verifyRetainedHelperLineage(r); err != nil {
		return err
	}
	return requireMissingTrigger(r.Contract.ID)
}

func checkRawCleanupTriggers(ctx context.Context, directory string, read func(string, int64) ([]byte, error)) error {
	dir, err := os.OpenFile(directory, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer dir.Close()
	seen := 0
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		entries, err := dir.ReadDir(64)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			seen++
			if seen > 4096 {
				return errors.New("managed cron directory exceeds the package custody inspection limit")
			}
			n, ok := strings.CutPrefix(entry.Name(), "fluxo-cron-")
			id, err := strconv.Atoi(n)
			if !ok || err != nil || id <= 0 || strconv.Itoa(id) != n {
				continue
			}
			raw, err := read(filepath.Join(directory, entry.Name()), 1<<20)
			if err != nil {
				return err
			}
			if strings.Contains(string(raw), PackageCleanupCommand) {
				return fmt.Errorf("managed cron file %s can still run raw package cleanup", entry.Name())
			}
		}
	}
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
