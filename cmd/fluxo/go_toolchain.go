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
	leaseID := ""
	if len(args) == 3 {
		if args[1] != "--installer-lease" || args[2] == "" {
			return errors.New(usage)
		}
		leaseID = args[2]
		if err := scheduler.VerifyInstallerLease(ctx, leaseID); err != nil {
			return err
		}
	} else {
		release, err := packages.Lifecycle(ctx, false)
		if err != nil {
			return err
		}
		defer release()
		unlock, err := packages.Acquire(ctx)
		if err != nil {
			return err
		}
		defer unlock()
	}
	dirs, err := nodeToolchainDataDirs()
	if err != nil {
		return err
	}
	for _, dir := range dirs {
		if _, err := os.Stat(filepath.Join(dir, "fluxo.db")); err == nil {
			if leaseID == "" {
				if err := phpupdate.CheckInstallerDatabase(ctx, dir); err != nil {
					return err
				}
			} else if err := phpupdate.VerifyInstallerUpgradeAfterStop(ctx, dir, leaseID, os.Stderr); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
	}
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
