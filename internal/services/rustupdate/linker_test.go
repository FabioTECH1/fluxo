package rustupdate

import (
	"context"
	_ "embed"
	"errors"
	"fluxo/internal/database"
	"fluxo/internal/services/packages"
	"fluxo/internal/syscmd"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

//go:embed linker_apt_test.py
var linkerAPTTest string

func TestRustLinkerReviewIsAdditiveAndExact(t *testing.T) {
	if err := exec.Command("/usr/bin/python3", "-I", "-c", "import apt, apt_pkg").Run(); err != nil {
		t.Skip("python3-apt is needed for resolver fixtures")
	}
	program := packages.APTNativeLock + "\n" + packages.UbuntuArchiveProvenance + "\n" + linkerAPT
	cmd := exec.Command("/usr/bin/python3", "-I", "-c", linkerAPTTest, program)
	if log, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Rust APT guard fixtures: %v\n%s", err, log)
	}
}

func TestRustMutationsRefuseDevelopmentAuthority(t *testing.T) {
	t.Setenv("FLUXO_ENV", "dev")
	if err := requireInstalledPanel(t.Context()); err == nil {
		t.Fatal("development authority accepted")
	}
}

func TestCommittedRustRetirementResumesWithoutReceipt(t *testing.T) {
	order := []string{}
	inspect := func() error { order = append(order, "inspect"); return nil }
	failedCommit := func() error { order = append(order, "commit"); return errors.New("journal unavailable") }
	remove := func() error { order = append(order, "remove"); return nil }
	if err := retireReviewedTree("claimed", inspect, failedCommit, remove); err == nil || !reflect.DeepEqual(order, []string{"inspect", "commit"}) {
		t.Fatalf("cleanup started before durable retirement: %v, %v", err, order)
	}
	order = nil
	if err := retireReviewedTree("retired", inspect, failedCommit, remove); err != nil || !reflect.DeepEqual(order, []string{"remove"}) {
		t.Fatalf("committed cleanup incorrectly needs old receipt %v, %v", err, order)
	}
	if err := retireReviewedTree("claimed", func() error {
		return errors.New("receipt inode changed")
	}, failedCommit, remove); err == nil {
		t.Fatal("receipt inode replacement was not rejected")
	}
}

func TestRustCompilerSwitchRetainsPreviousPinWithoutDeployment(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "test.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	if _, err := database.DB.Exec("INSERT INTO sites(id,domain,path,app_type) VALUES(2,'rust.test','/home/fluxo/rust.test','laravel-rust')"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"1.6.0", "1.7.0", "1.7.0"} {
		if err := applyPlan(t.Context(), Plan{Request: Request{Action: "select", SiteID: 2, Version: v}}, ""); err != nil {
			t.Fatal(err)
		}
	}
	var current, previous string
	if err := database.DB.QueryRow("SELECT version, previous_version FROM rust_site_compilers WHERE site_id=2").Scan(&current, &previous); err != nil || current != "1.7.0" || previous != "1.6.0" {
		t.Fatalf("unexpected current and retained compiler: %s %s %v", current, previous, err)
	}
}

func TestRustReviewExpiresDuringSQLiteWriterAdmission(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	db := database.DB
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(t.Context(), "BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}
	op := Operation{ID: "fresh", Request: Request{Action: "install", Version: "1.100.1"}, Status: "running"}
	plan := Plan{ID: "review", Expires: time.Now().Add(100 * time.Millisecond)}
	finished := make(chan error, 1)
	go func() { finished <- claimOperation(t.Context(), db, plan, op, []byte("{}")) }()
	<-time.After(time.Until(plan.Expires) + 25*time.Millisecond)
	if _, err := conn.ExecContext(t.Context(), "COMMIT"); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err == nil || !strings.Contains(err.Error(), "expired") {
		t.Fatalf("claim admitted after its review expired: %v", err)
	}
	var count int
	if err := db.QueryRow("SELECT count(*) FROM rust_toolchain_operations").Scan(&count); err != nil || count != 0 {
		t.Fatalf("expired claim persisted: %d, %v", count, err)
	}
}

func TestRustCatalogWritersCannotOverwriteNewerHighWater(t *testing.T) {
	old := database.DB
	if err := database.InitDB(filepath.Join(t.TempDir(), "panel.db")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.DB.Close(); database.DB = old })
	db := database.DB
	errs := make(chan error, 2)
	for _, version := range []string{"1.100.0", "1.100.1"} {
		go func(v string) { errs <- persistCatalog(t.Context(), db, v, []byte("[]"), "") }(version)
	}
	for range 2 {
		if err := <-errs; err != nil && !strings.Contains(err.Error(), "older stable release") {
			t.Fatal(err)
		}
	}
	var latest string
	if err := db.QueryRow("SELECT latest FROM rust_catalog").Scan(&latest); err != nil || latest != "1.100.1" {
		t.Fatalf("older concurrent write survived: %s %v", latest, err)
	}
	if err := persistCatalog(t.Context(), db, "1.100.0", []byte("[]"), "old"); err == nil {
		t.Fatal("stale concurrent writer could downgrade the saved stable release")
	}
}

func TestRustLinkerCancellationPreservesChildCustodyAfterAdmission(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	child, budget, err := linkerCommandContext(ctx, "apply")
	if err != nil || budget > time.Second || budget <= 0 {
		t.Fatalf("invalid linker preparation budget: %v, %v", budget, err)
	}
	cancel()
	if child.Err() != nil {
		t.Fatal("request cancellation would kill the admitted native package child")
	}
	if _, _, err := linkerCommandContext(ctx, "apply"); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled request admitted a new package child")
	}
	// Exercise the actual maintenance runner with a harmless child after
	// cancellation. It still waits for the synchronous handoff to exit.
	var output cappedAPTOutput
	if err := syscmd.RunMaintenance(child, "", &output, nil, "/usr/bin/python3", "-I", "-c", "import time; time.sleep(0.01); print('native handoff complete')"); err != nil {
		t.Fatal(err)
	}
	if output.content.String() != "native handoff complete\n" {
		t.Fatal("package custody returned before its child completed")
	}
}
