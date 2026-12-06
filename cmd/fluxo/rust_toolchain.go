package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fluxo/internal/bridge"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
)

// This is the tested bootstrap compiler, not a framework dependency pin.
const installerRustVersion = "1.100.1"

func installRustToolchain(args []string) error {
	const usage = "Usage: fluxo rust-toolchain phase | install [--installer-lease UUID]"
	if (len(args) != 1 && len(args) != 3) || args[0] != "install" && (args[0] != "phase" || len(args) != 1) {
		return errors.New(usage)
	}
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" {
		return errors.New("Rust compiler installation requires the installed root environment")
	}
	if dir := os.Getenv("FLUXO_DATA_DIR"); dir != "" && dir != "/var/lib/fluxo" {
		return errors.New("Rust installer requires the canonical Fluxo data directory")
	}
	executable, err := os.Executable()
	if err != nil || !rustInstallerCandidatePath(executable) {
		return errors.New("Rust bootstrap requires the staged Fluxo installer candidate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	if args[0] == "phase" {
		inspect, stop := context.WithTimeout(ctx, 15*time.Second)
		defer stop()
		provision, err := rustBootstrapPhase(inspect)
		if err != nil {
			return err
		}
		if provision {
			fmt.Println("provision")
		} else {
			fmt.Println("verify")
		}
		return nil
	}
	release, err := admitInstallerCompiler(ctx, args, usage)
	if err != nil {
		return err
	}
	defer release()
	if len(args) == 3 {
		packagesDone, err := packages.Acquire(ctx)
		if err != nil {
			return err
		}
		defer packagesDone()
	}
	unlock, err := packages.GoBuild(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := packages.GoBuildIdle(); err != nil {
		return err
	}
	provision, err := rustBootstrapPhase(ctx)
	if err != nil {
		return err
	}
	if err := laravelrust.NativeLinkerReady(ctx); err != nil {
		return err
	}
	if !provision {
		// A fresh installer may resume after its activation has started.
		// Its original toolchain must already be selected and verified.
		return laravelrust.VerifyBootstrap(ctx, installerRustVersion)
	}
	verify := func() error {
		provision, err := rustBootstrapPhase(ctx)
		if err != nil {
			return err
		}
		if !provision {
			return errors.New("fresh Rust bootstrap phase changed before publication")
		}
		return nil
	}
	distribution, err := laravelrust.SignedManifest(ctx, installerRustVersion)
	if err != nil {
		return err
	}
	if err := laravelrust.InstallDistribution(ctx, distribution, verify); err != nil {
		return err
	}
	if err := laravelrust.Ready(ctx, installerRustVersion); err != nil {
		return err
	}
	if err := laravelrust.SelectBootstrap(installerRustVersion, verify); err != nil {
		return err
	}
	fmt.Println("Verified Laravel Rust compiler", installerRustVersion)
	return nil
}

func rustBootstrapPhase(ctx context.Context) (bool, error) {
	const dataDir = "/var/lib/fluxo"
	admission, err := bridge.BaseInspect(ctx, dataDir)
	if err != nil {
		return false, err
	}
	intent, err := bridge.BaseFreshStatus(dataDir)
	if err != nil {
		return false, err
	}
	provision, err := rustBootstrapProvisioning(admission.Mode, intent)
	if err != nil {
		return false, err
	}
	return provision, bridge.BaseValidateFreshImage(dataDir, version)
}

func rustBootstrapProvisioning(mode string, intent *bridge.BaseFreshIntent) (bool, error) {
	if mode == "fresh-pending" && intent != nil {
		switch intent.Phase {
		case "pending":
			return true, nil
		case "activating", "complete":
			return false, nil
		}
	}
	return false, errors.New("Rust bootstrap requires the authenticated pending fresh Fluxo installation")
}

func rustInstallerCandidatePath(path string) bool {
	if filepath.Clean(path) != path || filepath.Dir(path) != "/usr/local/bin" {
		return false
	}
	name, ok := strings.CutPrefix(filepath.Base(path), ".fluxo-install.")
	return ok && len(name) == 6 && !strings.ContainsAny(name, ". /\t\r\n")
}
