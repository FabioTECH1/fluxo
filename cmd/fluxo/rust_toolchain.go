package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/packages"
)

// This is the tested bootstrap compiler, not a framework dependency pin.
const installerRustVersion = "1.100.1"

func installRustToolchain(args []string) error {
	const usage = "Usage: fluxo rust-toolchain install [--installer-lease UUID]"
	if (len(args) != 1 && len(args) != 3) || args[0] != "install" {
		return errors.New(usage)
	}
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" {
		return errors.New("Rust compiler installation requires the installed root environment")
	}
	if dir := os.Getenv("FLUXO_DATA_DIR"); dir != "" && dir != "/var/lib/fluxo" {
		return errors.New("Rust installer requires the canonical Fluxo data directory")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	release, err := admitInstallerCompiler(ctx, args, usage)
	if err != nil {
		return err
	}
	defer release()
	unlock, err := packages.GoBuild(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := packages.GoBuildIdle(); err != nil {
		return err
	}
	if err := laravelrust.NativeLinkerReady(ctx); err != nil {
		return err
	}
	distribution, err := laravelrust.SignedManifest(ctx, installerRustVersion)
	if err != nil {
		return err
	}
	existing, err := laravelrust.Installation(installerRustVersion)
	if os.IsNotExist(err) {
		if err := laravelrust.InstallDistribution(ctx, distribution); err != nil {
			return err
		}
	} else if err != nil || existing.ManifestSHA256 != distribution.ManifestSHA256 {
		return errors.New("existing Rust compiler does not match the pinned release receipt")
	}
	if err := laravelrust.Ready(ctx, installerRustVersion); err != nil {
		return err
	}
	if err := laravelrust.SelectBootstrap(installerRustVersion); err != nil {
		return err
	}
	fmt.Println("Verified Laravel Rust compiler", installerRustVersion)
	return nil
}
