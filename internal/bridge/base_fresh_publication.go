package bridge

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"

	"fluxo/internal/services/packages"
)

var freshCandidateName = regexp.MustCompile(`^\.fluxo-install\.[a-zA-Z0-9]{6}$`)

// BasePublishFresh consumes the staged executable that is actually running
// this action. Rebinding the fresh origin and initializing the database use
// the same lifecycle exclusion. Publication retains it through directory sync.
func BasePublishFresh(ctx context.Context, dataDir, version string) error {
	const destination = "/usr/local/bin/fluxo"
	candidate, err := os.Executable()
	if os.Geteuid() != 0 || dataDir != "/var/lib/fluxo" || err != nil ||
		filepath.Dir(candidate) != filepath.Dir(destination) || !freshCandidateName.MatchString(filepath.Base(candidate)) {
		return errors.New("fresh publication requires the staged Fluxo installer candidate")
	}
	return publishFreshExecutable(ctx, dataDir, version, candidate, destination, readCertifyingExecutable)
}

func publishFreshExecutable(ctx context.Context, dataDir, version, candidate, destination string, image func() ([]byte, error)) error {
	release, err := packages.Lifecycle(ctx, false)
	if err != nil {
		return err
	}
	defer release()
	packagesDone, err := packages.Acquire(ctx)
	if err != nil {
		return err
	}
	defer packagesDone()
	if _, err := os.Lstat(filepath.Join(dataDir, baseRecord)); !os.IsNotExist(err) {
		return errors.New("fresh publication requires an installation that has not been adopted")
	}
	intent, err := BaseFreshStatus(dataDir)
	if err != nil || intent == nil {
		return errors.Join(errors.New("fresh publication requires its protected installer origin"), err)
	}
	if intent.Phase == "pending" {
		if err := validatePendingFreshOrigin(ctx, dataDir, *intent); err != nil {
			return err
		}
	} else {
		if _, err := inspectInstallerRecoveryArchive(dataDir, intent.activationRecovery()); err != nil {
			return err
		}
		if err := panelStopped(ctx); err != nil {
			return err
		}
	}

	current, err := readProtected(destination, 128<<20)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	sameImage := err == nil && digest(current) == intent.ImageSHA256
	if sameImage {
		installed, err := protectedInfo(destination)
		if err != nil {
			return err
		}
		sameImage = installed.Mode() == 0755
	}
	if err == nil && !sameImage && intent.Phase != "pending" {
		return errors.New("installed Fluxo image differs from the exact fresh activation image")
	}
	staged, err := protectedInfo(candidate)
	if err != nil {
		return err
	}
	if staged.Mode() != 0755 {
		return errors.New("unsafe staged Fluxo executable mode")
	}
	data, err := image()
	if err != nil {
		return err
	}
	if err := requireFreshImage(*intent, digest(data), version); err != nil {
		return err
	}
	f, err := os.Open(candidate)
	if err != nil {
		return err
	}
	defer f.Close()
	bound, err := f.Stat()
	if err != nil || !sameObservation(staged, bound) {
		return errors.Join(errors.New("staged Fluxo executable changed during publication"), err)
	}
	if err := f.Sync(); err != nil {
		return err
	}
	named, err := protectedInfo(candidate)
	if err != nil || !sameObservation(bound, named) {
		return errors.Join(errors.New("staged Fluxo pathname changed during publication"), err)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if sameImage {
		err = os.Remove(candidate)
	} else {
		err = os.Rename(candidate, destination)
	}
	if err != nil {
		return err
	}
	return syncActivationDirectory(filepath.Dir(destination))
}
