package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"fluxo/internal/services/executiondomain"
)

const freshRecoveryExecutable = "/usr/local/bin/fluxo"

var freshRecoveryCandidateName = regexp.MustCompile(`^\.fluxo-maintenance-auth\.[a-z0-9_]{8}$`)

// InspectBaseFreshRecovery is called by the authenticated installer image.
// Verify the installed image before the shell may execute it for recovery.
func InspectBaseFreshRecovery(dataDir, version string) (bool, error) {
	if os.Geteuid() != 0 || dataDir != "/var/lib/fluxo" {
		return false, errors.New("fresh recovery inspection requires the installed root scope")
	}
	intent, err := BaseFreshStatus(dataDir)
	if err != nil || intent == nil || intent.Phase != "activating" {
		return false, err
	}
	candidate, err := os.Executable()
	if err != nil || !validFreshRecoveryCandidate(candidate) {
		return false, errors.New("fresh recovery inspection requires the authenticated installer candidate")
	}
	image, err := readCertifyingExecutable()
	if err != nil {
		return false, err
	}
	if err := requireFreshImage(*intent, digest(image), version); err != nil {
		return false, err
	}
	if err := verifyFreshRecoveryImage(freshRecoveryExecutable, intent.ImageSHA256); err != nil {
		return false, err
	}
	return true, nil
}

func validFreshRecoveryCandidate(path string) bool {
	return filepath.Clean(path) == path && filepath.Dir(path) == filepath.Dir(freshRecoveryExecutable) &&
		freshRecoveryCandidateName.MatchString(filepath.Base(path))
}

func verifyFreshRecoveryImage(path, expected string) error {
	info, err := protectedInfo(path)
	if err != nil || info.Mode() != 0755 {
		return errors.Join(errors.New("fresh recovery requires its exact protected executable"), err)
	}
	actual, err := activationProtectedHash(path, 128<<20)
	if err != nil || actual != expected {
		return errors.Join(errors.New("fresh recovery executable does not match the original image"), err)
	}
	return nil
}

// BaseRecoverFresh is the original installer's pre-provisioning retry. It
// delegates to the same exact initializer as a stopped-panel manual retry,
// with no permission to create a database, key or new activation plan.
func BaseRecoverFresh(ctx context.Context, dataDir, version, candidate string) (ExecutionActivationReport, error) {
	executable, err := os.Executable()
	if err != nil || executable != freshRecoveryExecutable || !validFreshRecoveryCandidate(candidate) {
		return ExecutionActivationReport{}, errors.New("fresh recovery requires the installed executable and authenticated installer candidate")
	}
	return initializeBaseFresh(ctx, dataDir, version, nil, candidate)
}

// Called under the initializer's exclusive lifecycle lease before it can
// promote a staged archive or request the existing guarded activation.
func validateBaseFreshRetry(ctx context.Context, dataDir, candidate string, intent BaseFreshIntent) error {
	if _, err := os.Lstat(filepath.Join(dataDir, baseRecord)); !os.IsNotExist(err) {
		return errors.New("early fresh recovery requires an installation that has not been adopted")
	}
	if intent.Phase != "activating" && intent.Phase != "complete" {
		return errors.New("early fresh recovery requires an exact activating origin")
	}
	if err := verifyFreshRecoveryNamespace(dataDir, intent.OperationID); err != nil {
		return err
	}
	if err := verifyFreshRecoveryImage(candidate, intent.ImageSHA256); err != nil {
		return err
	}
	if err := panelStopped(ctx); err != nil {
		return err
	}
	staged, err := inspectInstallerRecoveryArchive(dataDir, intent.activationRecovery())
	if err != nil {
		return fmt.Errorf("authenticate fresh activation archive: %w", err)
	}
	archive := filepath.Join(dataDir, "execution-activations", intent.OperationID)
	if staged {
		archive = installerStagedArchive(dataDir, intent.OperationID)
	}
	raw, err := readProtected(filepath.Join(archive, "plan.json"), 128<<20)
	if err != nil {
		return err
	}
	if err := validateInstallerPlan(intent.activationRecovery(), raw); err != nil {
		return err
	}
	var plan executionActivation
	if err := json.Unmarshal(raw, &plan); err != nil {
		return err
	}
	if err := validateFreshCreationPlan(plan); err != nil {
		return err
	}
	floor, err := executiondomain.ReadFloor(dataDir)
	if err != nil {
		return err
	}
	committed := floor != nil && floor.Phase == "committed"
	if committed {
		if staged {
			return errors.New("committed fresh recovery is missing its published activation archive")
		}
		if err := verifyBaseFreshFloor(dataDir, intent); err != nil {
			return err
		}
	} else {
		if intent.Phase == "complete" || staged && floor != nil {
			return errors.New("fresh recovery phase, reader floor and activation archive disagree")
		}
		if err := validateActivationFloorTransition(dataDir, plan, raw, floor); err != nil {
			return err
		}
	}
	id, database, err := activationDatabase(ctx, dataDir, false)
	if err != nil {
		return err
	}
	if id != intent.InstallationID || !committed && !sameHashes(database, plan.Database) {
		return errors.New("fresh recovery database differs from the archived installation")
	}
	return nil
}

func verifyFreshRecoveryNamespace(dataDir, operation string) error {
	for _, name := range []string{"execution-installer.json", "scheduler-installer.json"} {
		if _, err := os.Lstat(filepath.Join(dataDir, name)); !os.IsNotExist(err) {
			return errors.New("early fresh recovery found unrelated installer operation evidence")
		}
	}
	stages, err := filepath.Glob(filepath.Join(dataDir, ".execution-installer-*"))
	if err != nil || len(stages) > 1 || len(stages) == 1 && stages[0] != installerStagedArchive(dataDir, operation) {
		return errors.New("early fresh recovery found an unrelated staged activation")
	}
	parent := filepath.Join(dataDir, "execution-activations")
	if err := trustedDirectory(parent); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	dir, err := os.Open(parent)
	if err != nil {
		return err
	}
	defer dir.Close()
	names, err := dir.Readdirnames(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if len(names) > 1 || len(names) == 1 && names[0] != operation {
		return errors.New("early fresh recovery found unrelated published activation evidence")
	}
	return nil
}
