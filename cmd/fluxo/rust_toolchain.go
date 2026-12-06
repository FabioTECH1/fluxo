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
	executable, err := os.Executable()
	if err != nil || !rustInstallerCandidatePath(executable) {
		return errors.New("Rust bootstrap requires the staged Fluxo installer candidate")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	release, err := admitInstallerCompiler(ctx, args, usage)
	if err != nil {
		return err
	}
	defer release()
	admission, err := bridge.BaseInspect(ctx, "/var/lib/fluxo")
	if err != nil {
		return err
	}
	if admission.Mode != "fresh-pending" {
		return errors.New("Rust bootstrap requires a pending fresh Fluxo installation")
	}
	if err := bridge.BaseValidateFreshImage("/var/lib/fluxo", version); err != nil {
		return err
	}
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
	if err := laravelrust.InstallDistribution(ctx, distribution); err != nil {
		return err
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

func rustInstallerCandidatePath(path string) bool {
	if filepath.Clean(path) != path || filepath.Dir(path) != "/usr/local/bin" {
		return false
	}
	name, ok := strings.CutPrefix(filepath.Base(path), ".fluxo-install.")
	return ok && len(name) == 6 && !strings.ContainsAny(name, ". /\t\r\n")
}
