package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"fluxo/internal/bridge"
	"fluxo/internal/config"
	"fluxo/internal/database"
	"fluxo/internal/services/scheduler"
)

func baseInstallCommand(args []string) bool {
	if len(args) == 0 || args[0] != "base-install" {
		return false
	}
	if len(args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: fluxo base-install inspect|inspect-installer|bridge-command|supports-fresh-publication|prepare-fresh|publish-fresh|initialize-fresh|accept")
		os.Exit(2)
	}
	if args[1] == "bridge-command" {
		fmt.Fprintln(os.Stdout, bridge.BaseBridgeInstallCommand())
		return true
	}
	if args[1] == "supports-fresh-publication" {
		fmt.Fprintln(os.Stdout, "1")
		return true
	}
	dataDir := os.Getenv("FLUXO_DATA_DIR")
	if dataDir == "" {
		dataDir = "/var/lib/fluxo"
	}
	scheduler.SetDatabasePath(filepath.Join(dataDir, "fluxo.db"))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var result any
	var err error
	switch args[1] {
	case "inspect", "inspect-installer":
		result, err = bridge.BaseInspect(ctx, dataDir)
	case "prepare-fresh":
		err = bridge.BasePrepareFresh(ctx, dataDir, version)
	case "publish-fresh":
		err = bridge.BasePublishFresh(ctx, dataDir, version)
	case "initialize-fresh":
		result, err = bridge.BaseInitializeFresh(ctx, dataDir, version, func() error {
			if err := database.InitBaseDB(filepath.Join(dataDir, "fluxo.db")); err != nil {
				return err
			}
			if err := database.DB.Close(); err != nil {
				return err
			}
			return config.InitEncryption(dataDir)
		})
	case "accept":
		result, err = bridge.BaseAccept(ctx, dataDir, os.Getenv("FLUXO_BASE_INSTALLER_LEASE_ID"))
	default:
		err = errors.New("unknown base installer action")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if args[1] == "inspect-installer" {
			admission, _ := result.(bridge.BaseAdmission)
			json.NewEncoder(os.Stdout).Encode(map[string]string{
				"refusal_action": bridge.BaseInstallerRefusal(ctx, dataDir, admission),
			})
		}
		os.Exit(1)
	}
	if result != nil {
		json.NewEncoder(os.Stdout).Encode(result)
	}
	return true
}
