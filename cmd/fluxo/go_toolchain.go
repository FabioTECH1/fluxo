package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/phpupdate"
	"fluxo/internal/services/scheduler"
)

func installGoToolchain(args []string) error {
	const usage = "Usage: fluxo go-toolchain install [--installer-lease UUID]"
	if len(args) != 1 && len(args) != 3 || len(args) > 0 && args[0] != "install" {
		return errors.New(usage)
	}
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" {
		return errors.New("Go compiler installation requires the installed root environment")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	releaseHost, err := admitInstallerCompiler(ctx, args, usage)
	if err != nil {
		return err
	}
	defer releaseHost()
	release, err := gotoolchain.BootstrapRelease()
	if err != nil {
		return err
	}
	stage, err := gotoolchain.Stage(ctx, release)
	if err != nil {
		return err
	}
	defer stage.Close()
	installed, err := stage.Publish(ctx)
	if err != nil {
		return err
	}
	if err := gotoolchain.SelectBootstrap(); err != nil {
		return err
	}
	fmt.Println("Verified Laravel Go compiler", installed.Release.Version)
	return nil
}

// admitInstallerCompiler preserves the installer's lease or the normal
// exclusive lifecycle/package locks through a compiler publication.
func admitInstallerCompiler(ctx context.Context, args []string, usage string) (_ func(), failure error) {
	closeHost := func() {}
	defer func() {
		if failure != nil {
			closeHost()
		}
	}()
	leaseID := ""
	if len(args) == 3 {
		if args[1] != "--installer-lease" || args[2] == "" {
			return nil, errors.New(usage)
		}
		leaseID = args[2]
		if err := scheduler.VerifyInstallerLease(ctx, leaseID); err != nil {
			return nil, err
		}
	} else {
		release, err := packages.Lifecycle(ctx, false)
		if err != nil {
			return nil, err
		}
		closeHost = release
		unlock, err := packages.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		closeHost = func() { unlock(); release() }
	}
	dirs, err := nodeToolchainDataDirs()
	if err != nil {
		return nil, err
	}
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "fluxo.db")); err == nil {
			if leaseID == "" {
				if err := phpupdate.CheckInstallerDatabase(ctx, dir); err != nil {
					return nil, err
				}
			} else if err := phpupdate.VerifyInstallerUpgradeAfterStop(ctx, dir, leaseID, os.Stderr); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	return closeHost, nil
}
