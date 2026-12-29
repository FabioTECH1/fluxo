package main

import (
	"context"
	"encoding/json"
	"flag"
	"fluxo/internal/services/cron"
	"fluxo/internal/services/executiondomain"
	"fluxo/internal/services/maintenancetask"
	"fluxo/internal/services/scheduler"
	"fluxo/internal/syscmd"
	"fmt"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"fluxo/internal/bridge"
	"fluxo/internal/config"
	"fluxo/internal/database"
	"fluxo/internal/releaseinfo"
	"fluxo/internal/server"
	backupservice "fluxo/internal/services/backup"
	"fluxo/internal/services/bootstrap"
	"fluxo/internal/services/deploy"
	"fluxo/internal/services/hostsystem"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
	"fluxo/internal/services/nginx"
	"fluxo/internal/services/nodetoolchain"
	"fluxo/internal/services/nodeupdate"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/phpupdate"
	"fluxo/internal/services/rustupdate"
	"fluxo/internal/terminal"
	"github.com/google/uuid"
)

var version = "dev"

func ensureNginxUnknownHostGuard() {
	if err := nginx.EnsureDefaultServer(context.Background()); err == nil {
		return
	} else {
		log.Printf("Warning: failed to install Nginx unknown-host guard: %v", err)
	}

	go func() {
		delay := time.Minute
		for {
			timer := time.NewTimer(delay)
			<-timer.C
			if err := nginx.EnsureDefaultServer(context.Background()); err == nil {
				log.Println("Nginx unknown-host guard installed successfully.")
				return
			} else {
				log.Printf("Warning: Nginx unknown-host guard retry failed: %v", err)
			}
			if delay < 30*time.Minute {
				delay *= 2
				if delay > 30*time.Minute {
					delay = 30 * time.Minute
				}
			}
		}
	}()
}

// main initializes the Fluxo daemon: database, encryption, admin token, and HTTP server.
func main() {
	if len(os.Args) > 1 && os.Args[1] == "panel-update-worker" {
		if len(os.Args) != 3 {
			os.Exit(2)
		}
		if err := hostsystem.ExecutePanelUpdate(os.Args[2], version); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := validateFixedCommandArguments(os.Args[1:]); err != nil {
		reportCommandError(os.Args[1:], err)
		os.Exit(2)
	}
	if len(os.Args) == 4 && os.Args[1] == "laravel-rust-build-plan" {
		if os.Geteuid() == 0 {
			fmt.Fprintln(os.Stderr, "Rust build inspection must run without root privileges")
			os.Exit(1)
		}
		if err := laravelrust.ManagedBuildPlan(os.Args[3], os.Args[2], os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 {
		var err error
		switch os.Args[1] {
		case "laravel-go-ssr-mode":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			var config laravelgo.SSRConfig
			config, err = laravelgo.ReadSSRConfig(os.Args[2])
			if err == nil {
				fmt.Println(config.Mode)
			}
		case "laravel-go-prepare-ssr":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelgo.PrepareSSRAssets(os.Args[2])
		case "laravel-go-stage-ssr":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelgo.StageSSRAssets(os.Args[2], os.Args[3])
		case "laravel-go-capture-ssr":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelgo.CaptureSSRAssets(context.Background(), os.Args[2], os.Args[3])
		case "laravel-rust-selection":
			var digest string
			digest, err = laravelrust.OfflineSelection(os.Args[2], os.Args[3])
			if err != nil {
				fmt.Println("workspace: " + err.Error())
				err = nil
			} else {
				fmt.Println(digest)
			}
		case "laravel-rust-prepare-assets":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelrust.PrepareAssets(os.Args[2], os.Args[3])
		case "laravel-rust-copy-assets":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelrust.CopyAssets(os.Args[2], os.Args[3], os.Args[4], os.Args[5], os.Args[6] == "true")
		case "laravel-rust-verify-assets":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelrust.VerifyCapturedAssets(os.Args[2], os.Args[3], os.Args[4], os.Args[5] == "true")
		case "laravel-rust-validate-features":
			if os.Geteuid() == 0 {
				os.Exit(2)
			}
			err = laravelrust.ValidateSelectedFeatures(os.Stdin, os.Args[2], os.Args[3])
		default:
			goto normalStartup
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
normalStartup:
	if executionMetadata(os.Args[1:]) {
		return
	}
	if err := preflightExecutionCommand(os.Args[1:]); err != nil {
		reportCommandError(os.Args[1:], err)
		reportInstallerFailure(err, "", "execution_check")
		os.Exit(1)
	}
	if len(os.Args) > 1 && os.Args[1] == "server-reboot-execute" {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
		defer cancel()
		if err := hostsystem.ExecuteInstalledReboot(ctx, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--bridge-support" {
		fmt.Println(bridge.Contract)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--bridge-contract" {
		contract := map[string]any{"contract": bridge.Contract, "role": "base", "historical_startup_supported": false, "recovery_policy": "retain-current-and-historical-live-recovery", "base_contract": bridge.BaseContract, "admission": "automatic-normal-installer", "bridge_release": "v0.4.59", "certification": "optional-legacy-stopped-panel-command"}
		json.NewEncoder(os.Stdout).Encode(contract)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "baseline-bridge" {
		if len(os.Args) != 3 || (os.Args[2] != "inspect" && os.Args[2] != "certify" && os.Args[2] != "verify") {
			fmt.Fprintln(os.Stderr, "Usage: fluxo baseline-bridge inspect|certify|verify")
			os.Exit(2)
		}
		// Do not call LoadConfig, InitDB or encryption initialization: even an
		// inspection of a damaged installation must not create replacement state.
		dataDir := os.Getenv("FLUXO_DATA_DIR")
		if dataDir == "" {
			dataDir = "/var/lib/fluxo"
		}
		scheduler.SetDatabasePath(filepath.Join(dataDir, "fluxo.db"))
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		var report bridge.Report
		var err error
		switch os.Args[2] {
		case "inspect":
			report, err = bridge.Inspect(ctx, dataDir)
		case "certify":
			report, err = bridge.Certify(ctx, dataDir, version)
		case "verify":
			report, err = bridge.Require(ctx, dataDir)
		}
		if encodeErr := json.NewEncoder(os.Stdout).Encode(report); encodeErr != nil {
			fmt.Fprintln(os.Stderr, encodeErr)
			os.Exit(1)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if !report.Ready {
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "tinker-execute" {
		if err := syscmd.ExecuteTinker(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "Tinker could not start or exited unsuccessfully")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--installer-runtime-recovery-support" {
		fmt.Println("1")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "installer-runtime-state" {
		if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" || !filepath.IsAbs(os.Getenv("FLUXO_DATA_DIR")) {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		status, err := nodeupdate.InstallerRuntimeState(ctx, os.Getenv("FLUXO_DATA_DIR"))
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		json.NewEncoder(os.Stdout).Encode(status)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "system-task-diagnostics" {
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "System-task diagnostics require root")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		json.NewEncoder(os.Stdout).Encode(maintenancetask.Diagnostics(ctx))
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "system-task-reconcile" {
		cfg := config.LoadConfig()
		if os.Geteuid() != 0 || cfg.Env != "prod" || !filepath.IsAbs(cfg.DataDir) {
			fmt.Fprintln(os.Stderr, "System-task reconciliation requires explicit root production configuration")
			os.Exit(2)
		}
		if err := database.InitBaseDB(cfg.DBPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		defer database.DB.Close()
		scheduler.SetDatabasePath(cfg.DBPath)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := maintenancetask.ReconcileInvocations(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := cron.ReconcileSystemTasks(ctx); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--system-task-support" {
		fmt.Println("3")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--system-task-required-support" {
		required, err := maintenancetask.RequiredSupport()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(required)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--system-task-compatibility-required" {
		required, err := maintenancetask.CompatibilityRequired()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if required {
			fmt.Println("1")
		} else {
			fmt.Println("0")
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "system-task-apt-refuse" {
		fmt.Fprintln(os.Stderr, "Package removal requires a reviewed script/trigger plan; no dpkg effects were authorized.")
		os.Exit(1)
	}
	if len(os.Args) == 3 && os.Args[1] == "system-task-application" {
		if err := maintenancetask.ExecuteApplication(context.Background(), os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "system-task-execute" {
		if err := maintenancetask.Execute(context.Background(), os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 4 && (os.Args[1] == "system-task-dispatch" || os.Args[1] == "system-task-receipt") {
		id, err := strconv.Atoi(os.Args[2])
		if err != nil || id <= 0 {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if os.Args[1] == "system-task-receipt" {
			err = maintenancetask.ReceiveReceipt(ctx, id, os.Args[3])
		} else {
			var out string
			out, err = maintenancetask.Dispatch(ctx, id, os.Args[3])
			if out != "" {
				fmt.Println(out)
			}
		}
		if err != nil {
			reportCommandError(os.Args[1:], err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "--node-migration-support" {
		fmt.Println("1")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--node-update-support" {
		fmt.Println("1")
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "node-update-worker" {
		if len(os.Args) != 3 || os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" || !filepath.IsAbs(os.Getenv("FLUXO_DATA_DIR")) {
			fmt.Fprintln(os.Stderr, "Node.js maintenance requires root, production configuration and an operation UUID")
			os.Exit(2)
		}
		if _, err := uuid.Parse(os.Args[2]); err != nil {
			os.Exit(2)
		}
		cfg := config.LoadConfig()
		scheduler.SetDatabasePath(cfg.DBPath)
		if err := database.InitBaseDB(cfg.DBPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := nodeupdate.NewManager(cfg.DataDir).RunWorker(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "scheduler-installer-verify" || len(os.Args) == 3 && os.Args[1] == "scheduler-installer-verify-upgrade" {
		if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" || !filepath.IsAbs(os.Getenv("FLUXO_DATA_DIR")) {
			os.Exit(2)
		}
		verifyTimeout := 10 * time.Second
		if len(os.Args) == 3 {
			verifyTimeout = 90 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), verifyTimeout)
		defer cancel()
		scheduler.SetDatabasePath(filepath.Join(os.Getenv("FLUXO_DATA_DIR"), "fluxo.db"))
		var err error
		if len(os.Args) == 3 {
			err = phpupdate.VerifyInstallerUpgradeAfterStop(ctx, os.Getenv("FLUXO_DATA_DIR"), os.Args[2], os.Stderr)
		} else {
			err = phpupdate.CheckInstallerDatabase(ctx, os.Getenv("FLUXO_DATA_DIR"))
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			reportInstallerFailure(err, "scheduler_verify", "scheduler_verify_failed")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--scheduler-compatibility-required" {
		required, err := scheduler.CompatibilityRequired()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if required {
			fmt.Println("1")
		} else {
			fmt.Println("0")
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--scheduler-required-support" {
		required, err := scheduler.RequiredSupport()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println(required)
		return
	}
	if len(os.Args) == 2 && (os.Args[1] == "scheduler-diagnostics" || os.Args[1] == "scheduler-verify-panel") {
		if os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "Scheduler commands require root")
			os.Exit(2)
		}
		cfg := config.LoadConfig()
		// SSH support commands target the installed server by default, without
		// initializing/migrating its database or starting the HTTP daemon.
		if os.Getenv("FLUXO_ENV") == "" && os.Getenv("FLUXO_DATA_DIR") == "" {
			cfg.DataDir, cfg.DBPath = "/var/lib/fluxo", "/var/lib/fluxo/fluxo.db"
		}
		scheduler.SetDatabasePath(cfg.DBPath)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if os.Args[1] == "scheduler-verify-panel" {
			if err := phpupdate.VerifySchedulerPanel(ctx, cfg.DataDir); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			terminal.Println(os.Stdout, terminal.Success, "Manual Scheduler boundary verified. Review the PHP update again; cron migration and background-process checks still apply.")
			return
		}
		if err := json.NewEncoder(os.Stdout).Encode(scheduler.DiagnosticBundle(ctx)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "scheduler-installer-policy" {
		if os.Geteuid() != 0 || (os.Args[2] != "fresh" && os.Args[2] != "existing") {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		json.NewEncoder(os.Stdout).Encode(scheduler.InstallerPolicy(ctx, os.Args[2] == "existing"))
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--scheduler-support" {
		fmt.Println(executiondomain.SchedulerCompiledReaderSupport)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "scheduler-bootstrap" {
		if len(os.Args) != 3 {
			os.Exit(2)
		}
		if err := scheduler.Bootstrap(context.Background(), os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "scheduler-worker" {
		if len(os.Args) != 5 {
			os.Exit(2)
		}
		fd, err := strconv.Atoi(os.Args[4])
		if err != nil || fd < 3 {
			os.Exit(2)
		}
		if err = scheduler.ExecuteWorker(context.Background(), os.Args[2], os.Args[3], fd); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "scheduler-execute" {
		if err := scheduler.Execute(context.Background(), os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "scheduler-installer-release" {
		if err := scheduler.SignalUpgrade(context.Background(), os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "scheduler-installer-lease" {
		if os.Getenv("FLUXO_ENV") != "prod" {
			os.Exit(2)
		}
		parent, err := strconv.Atoi(os.Args[2])
		if err != nil {
			os.Exit(2)
		}
		if err := phpupdate.HoldInstallerLease(os.Getenv("FLUXO_DATA_DIR"), parent, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			reportInstallerFailure(err, "scheduler_lease", "scheduler_admission")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "scheduler-dispatch" {
		if len(os.Args) != 3 && len(os.Args) != 4 {
			os.Exit(2)
		}
		id, err := strconv.Atoi(os.Args[2])
		if err != nil || id <= 0 {
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if len(os.Args) == 4 {
			if err = scheduler.EntryReceipt(ctx, id, os.Args[3]); err != nil {
				reportCommandError(os.Args[1:], err)
				os.Exit(1)
			}
		}
		if _, err = scheduler.Dispatch(ctx, id); err != nil {
			reportCommandError(os.Args[1:], err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 4 && os.Args[1] == "scheduler-migration" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := scheduler.Receipt(ctx, os.Args[2], os.Args[3], 0); err != nil {
			reportCommandError(os.Args[1:], err)
			os.Exit(1)
		}
		return
	}

	if len(os.Args) == 2 && os.Args[1] == "--php-repository-support" {
		fmt.Println("1")
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "php-repository-setup" {
		if os.Getenv("FLUXO_ENV") != "prod" || !filepath.IsAbs(os.Getenv("FLUXO_DATA_DIR")) {
			fmt.Fprintln(os.Stderr, "Repository setup requires explicit production configuration")
			os.Exit(2)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		if err := phpupdate.SetupRepositoryFromInstaller(ctx, os.Getenv("FLUXO_DATA_DIR")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && (os.Args[1] == "php-update-worker" || os.Args[1] == "php-update-transaction") {
		if len(os.Args) != 3 || os.Geteuid() != 0 {
			fmt.Fprintln(os.Stderr, "PHP maintenance requires root and an operation UUID")
			os.Exit(2)
		}
		if _, err := uuid.Parse(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, "Invalid operation UUID")
			os.Exit(2)
		}
		if os.Getenv("FLUXO_ENV") != "prod" || !filepath.IsAbs(os.Getenv("FLUXO_DATA_DIR")) {
			fmt.Fprintln(os.Stderr, "PHP maintenance requires explicit production configuration and an absolute data directory")
			os.Exit(2)
		}
		cfg := config.LoadConfig()
		scheduler.SetDatabasePath(cfg.DBPath)
		if err := database.InitBaseDB(cfg.DBPath); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		m := phpupdate.NewManager(cfg.DataDir)
		var err error
		if os.Args[1] == "php-update-worker" {
			err = m.RunWorker(os.Args[2])
		} else {
			err = m.RunTransaction(os.Args[2])
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "rust-package-worker" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := rustupdate.RunPackageWorker(ctx, os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	// The installer may inherit a private umask (including through sudo-rs).
	// Shared tool executables must remain traversable by the deployment user.
	// Limit this to the dedicated install process, never the daemon or caller.
	if len(os.Args) >= 3 && os.Args[2] == "install" {
		switch os.Args[1] {
		case "node-toolchain", "python-toolchain", "go-toolchain", "rust-toolchain":
			syscall.Umask(0022)
		}
	}
	if len(os.Args) > 1 && os.Args[1] == "rust-toolchain" {
		if err := installRustToolchain(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			reportInstallerFailure(err, "rust_toolchain", "runtime_setup")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "go-toolchain" {
		if err := installGoToolchain(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			reportInstallerFailure(err, "go_toolchain", "runtime_setup")
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "node-toolchain" {
		preserve, installerLease, argErr := parseNodeToolchainArgs(os.Args[2:])
		if argErr != nil {
			terminal.Println(os.Stderr, terminal.Error, argErr)
			os.Exit(2)
		}
		if os.Geteuid() != 0 {
			terminal.Println(os.Stderr, terminal.Error, "Node.js toolchain installation must run as root")
			os.Exit(1)
		}
		dataDirs, err := nodeToolchainDataDirs()
		if err != nil {
			terminal.Println(os.Stderr, terminal.Error, err)
			reportInstallerFailure(err, "node_admission", "state_failed")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		if installerLease != "" {
			if err := scheduler.VerifyInstallerLease(ctx, installerLease); err != nil {
				terminal.Println(os.Stderr, terminal.Error, err)
				reportInstallerFailure(err, "node_admission", "scheduler_admission")
				os.Exit(1)
			}
		} else {
			lease, err := packages.Lifecycle(ctx, false)
			if err != nil {
				terminal.Println(os.Stderr, terminal.Error, err)
				reportInstallerFailure(err, "node_admission", "lock_failed")
				os.Exit(1)
			}
			defer lease()
		}
		for _, dataDir := range dataDirs {
			if _, err := os.Stat(filepath.Join(dataDir, "fluxo.db")); err == nil {
				check := phpupdate.CheckInstallerDatabase
				if installerLease != "" {
					// Cron receipts can appear after the initial lease/snapshot.
					// Use the same bounded, ownership-rechecked admission as the
					// post-stop installer phase before any Node mutation starts.
					check = func(ctx context.Context, dataDir string) error {
						return phpupdate.VerifyInstallerUpgradeAfterStop(ctx, dataDir, installerLease, os.Stderr)
					}
				}
				if err = check(ctx, dataDir); err != nil {
					terminal.Println(os.Stderr, terminal.Error, err)
					reportInstallerFailure(err, "node_admission", "maintenance_check")
					os.Exit(1)
				}
			} else if !os.IsNotExist(err) {
				terminal.Println(os.Stderr, terminal.Error, err)
				reportInstallerFailure(err, "node_admission", "state_failed")
				os.Exit(1)
			}
		}
		operation := nodetoolchain.InstallWithProgress
		if preserve {
			operation = nodetoolchain.PreserveWithProgress
		}
		status, err := operation(ctx, func(message string) {
			fmt.Println(message)
		})
		if err != nil {
			terminal.Println(os.Stderr, terminal.Error, "Node.js toolchain check failed:", err)
			reportInstallerFailure(err, "node_toolchain", "runtime_setup")
			os.Exit(1)
		}
		terminal.Printf(os.Stdout, terminal.Success, "Node.js toolchain ready: Node.js %s, npm %s, pnpm %s, Yarn %s, Corepack %s, Bun %s\n",
			status.Version, status.NPM, status.PNPM, status.Yarn, status.Corepack, status.Bun)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "python-toolchain" {
		if len(os.Args) != 3 || os.Args[2] != "install" {
			terminal.Println(os.Stderr, terminal.Error, "Usage: fluxo python-toolchain install")
			os.Exit(2)
		}
		if os.Geteuid() != 0 {
			terminal.Println(os.Stderr, terminal.Error, "Python application support installation must run as root")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		status, err := installPythonToolchain(ctx)
		if err != nil {
			terminal.Println(os.Stderr, terminal.Error, "Python application support installation failed:", err)
			reportInstallerFailure(err, "python_toolchain", "runtime_setup")
			os.Exit(1)
		}
		pip := "pip in virtual environments"
		if status.Pip != "" {
			pip = "pip " + status.Pip
		}
		terminal.Printf(os.Stdout, terminal.Success, "Python application support ready: Python %s, %s, uv %s\n", status.Version, pip, status.UV)
		return
	}

	resetToken := flag.Bool("reset-token", false, "Reset the admin token and report the configured username")
	showAdminUsername := flag.Bool("show-admin-username", false, "Print the configured admin username")
	showVersion := flag.Bool("version", false, "Print version and exit")
	supportsNodeToolchain := flag.Bool("supports-node-toolchain", false, "Report support for managed Node.js toolchains")
	supportsPythonToolchain := flag.Bool("supports-python-toolchain", false, "Report support for managed Python application tools")
	supportsGoToolchain := flag.Bool("supports-go-toolchain", false, "Report support for the Laravel Go compiler")
	installerToolVersions := flag.Bool("installer-tool-versions", false, "Print release-pinned installer tool versions")
	flag.Parse()
	if flag.NArg() != 0 {
		terminal.Println(os.Stderr, terminal.Error, "Unrecognized command or invalid arguments")
		os.Exit(2)
	}

	if *supportsNodeToolchain {
		fmt.Println("supported")
		return
	}
	if *supportsPythonToolchain || *supportsGoToolchain {
		fmt.Println("supported")
		return
	}
	if *installerToolVersions {
		composer, composerSHA256, wpCLI, err := releaseinfo.InstallerToolVersions()
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Printf("composer=%s\ncomposer-sha256=%s\nwp-cli=%s\n", composer, composerSHA256, wpCLI)
		return
	}

	if *showVersion {
		fmt.Println("fluxo version", version)
		return
	}
	if *resetToken && *showAdminUsername {
		fmt.Fprintln(os.Stderr, "Use only one account recovery command at a time")
		os.Exit(2)
	}

	if (*resetToken || *showAdminUsername) && os.Geteuid() != 0 {
		fmt.Fprintln(os.Stderr, "Account recovery commands must run as root")
		os.Exit(1)
	}

	server.Version = version

	cfg := config.LoadConfig()
	scheduler.SetDatabasePath(cfg.DBPath)

	// With no explicit data configuration, CLI recovery should target an installed server.
	useInstalledRecoveryDB := os.Getenv("FLUXO_ENV") == "" && os.Getenv("FLUXO_DATA_DIR") == ""
	if (*resetToken || *showAdminUsername) && useInstalledRecoveryDB {
		if _, err := os.Stat("/var/lib/fluxo/fluxo.db"); err == nil {
			cfg.DBPath = "/var/lib/fluxo/fluxo.db"
			cfg.DataDir = "/var/lib/fluxo"
			cfg.Env = "prod"
		}
	}
	if *showAdminUsername {
		if err := bootstrap.ShowAdminUsername(cfg.DBPath, os.Stdout); err != nil {
			log.Fatalf("Failed to retrieve admin username: %v", err)
		}
		return
	}

	if cfg.Env == "prod" {
		admission, admissionErr := bridge.BaseInspect(context.Background(), cfg.DataDir)
		if admissionErr != nil || admission.Mode != "base" {
			log.Fatalf("Base admission required before startup; run the normal installer: %v", admissionErr)
		}
	}
	err := database.InitBaseDB(cfg.DBPath)
	if err != nil {
		log.Fatalf("Database initialization failed: %v", err)
	}
	if *resetToken {
		bootstrap.ResetAdminToken(cfg.DataDir, cfg.Env == "prod", os.Stdout)
		return
	}
	if cfg.Env == "prod" {
		recoveryCtx, recoveryCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer recoveryCancel()
		if err := nodetoolchain.RecoverInterruptedInstall(recoveryCtx); err != nil {
			log.Fatalf("Interrupted Node.js toolchain recovery failed: %v", err)
		}
	}

	if cfg.Env == "prod" {
		if err := phpupdate.ReconcileSchedulerHolds(context.Background()); err != nil {
			log.Fatalf("Scheduler maintenance reconciliation failed: %v", err)
		}
		if err := cron.ReconcileSchedulers(context.Background()); err != nil {
			log.Printf("Warning: %v", err)
		}
	}

	log.Println("Starting Fluxo daemon...")

	log.Println("Database initialized successfully.")
	if _, keyErr := os.Lstat(filepath.Join(cfg.DataDir, "encryption.key")); os.IsNotExist(keyErr) {
		protected, err := database.HasEncryptedSecrets()
		if err != nil {
			log.Fatalf("Existing secret inspection failed: %v", err)
		}
		if protected {
			log.Fatal("Encryption key is missing for existing encrypted data; restore the original key before starting Fluxo")
		}
	}
	if err := config.InitEncryption(cfg.DataDir); err != nil {
		log.Fatalf("Encryption initialization failed: %v", err)
	}

	// Historical plaintext conversion belongs to the published bridge.
	if err := database.ValidateBaseSecrets(); err != nil {
		log.Fatalf("Stored credential validation failed: %v", err)
	}
	// The existing settings API still writes an encrypted settings token.
	// Retain its transactional account synchronization as live compatibility.
	if err := database.MigrateLegacyGitHubPAT(); err != nil {
		log.Fatalf("GitHub settings synchronization failed: %v", err)
	}

	// Clean up any deployments left in 'running' state on startup
	serverContext, stopServer := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopServer()
	deploy.SetServiceContext(serverContext)
	if err := database.InterruptRunningDeployments(); err != nil {
		log.Printf("Warning: failed to clean up running deployments: %v", err)
	}

	// Resume any queued deployments from before the restart
	rows, err := database.DB.Query(`SELECT DISTINCT d.site_id FROM deployments d
		JOIN sites s ON s.id = d.site_id
		WHERE d.status = 'pending' AND COALESCE(s.deletion_status, '') = ''`)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var siteID int
			if err := rows.Scan(&siteID); err == nil {
				log.Printf("Resuming queued deployments for site %d", siteID)
				deploy.Enqueue(siteID)
			}
		}
	}

	bootstrap.InitAdminToken(cfg.DataDir, cfg.Env == "prod")
	bootstrap.InitFluxoUser(cfg.DataDir)
	if cfg.Env == "prod" {
		go func() {
			// Installer admission can remain closed during initial panel health checks.
			// Retry registration afterward without restarting jobs or changing schedules.
			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
				bootstrap.ReconcileDefaultCrons()
				err := cron.ReconcileSystemTasks(ctx)
				cancel()
				if err == nil {
					return
				}
				log.Printf("Scheduled-job coordination pending: %v", err)
				<-ticker.C
			}
		}()
	}
	if cfg.Env == "prod" {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		if err := nginx.MigrateTrafficListener(ctx); err != nil {
			log.Printf("Warning: Nginx traffic listener migration pending: %v", err)
		}
		cancel()
	}
	ensureNginxUnknownHostGuard()

	// pprof debugging server bound to loopback only — not exposed externally.
	go func() {
		log.Println("Starting pprof server on 127.0.0.1:6060")
		if err := http.ListenAndServe("127.0.0.1:6060", nil); err != nil {
			log.Printf("pprof failed: %v\n", err)
		}
	}()

	backupManager := backupservice.NewManager(cfg.DataDir)
	backupManager.Start(context.Background())
	srv := server.NewServer(backupManager, cfg.DataDir, cfg.Env == "prod")
	srv.Start(serverContext)
	defer func() {
		if serverContext.Err() == nil {
			return
		}
		drainContext, cancel := context.WithTimeout(context.Background(), 2*time.Minute+20*time.Second)
		defer cancel()
		if err := deploy.WaitForRustDeployments(drainContext); err != nil {
			log.Printf("Rust deployment recovery has not finished at service shutdown: %v", err)
		}
	}()

	// Start SQLite daily backup in background (prod only).
	if cfg.Env == "prod" {
		go database.BackupLoop(cfg.DBPath, cfg.DataDir)
	}

	port := ":" + cfg.Port

	if os.Getenv("FLUXO_USE_HTTP") == "1" {
		log.Printf("Listening on http://0.0.0.0%s (FLUXO_USE_HTTP=1)\n", port)
		httpServer := &http.Server{
			Addr:              port,
			Handler:           srv,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
		go func() {
			<-serverContext.Done()
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			srv.StopTinker(shutdownCtx)
			_ = httpServer.Shutdown(shutdownCtx)
		}()
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server failed: %v", err)
		}
		return
	}

	tlsConfig, err := config.LoadOrGenerateTLS(cfg.DataDir)
	if err != nil {
		log.Fatalf("TLS initialization failed: %v", err)
	}

	httpsServer := &http.Server{
		Addr:              port,
		Handler:           srv,
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("Listening on https://0.0.0.0%s\n", port)
	go func() {
		<-serverContext.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		srv.StopTinker(shutdownCtx)
		_ = httpsServer.Shutdown(shutdownCtx)
	}()
	if err := httpsServer.ListenAndServeTLS("", ""); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server failed: %v", err)
	}
}
