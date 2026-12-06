package rustupdate

import (
	"errors"
	"fluxo/internal/database"
	"fluxo/internal/services/laravelrust"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRustLinkerReviewIsAdditiveAndExact(t *testing.T) {
	plan, err := parseLinkerPlan("Inst libc6-dev (2.39-0ubuntu8.12 Ubuntu:24.04/noble [amd64])\nInst gcc (4:13.2.0-7ubuntu1 Ubuntu:24.04/noble [amd64])\n")
	if err != nil || !reflect.DeepEqual(plan, []string{"gcc=4:13.2.0-7ubuntu1", "libc6-dev=2.39-0ubuntu8.12"}) {
		t.Fatalf("unexpected plan %v, %v", plan, err)
	}
	for _, text := range []string{"Inst libc6 [old] (new repo)", "Remv nginx [version]", "Conf gcc"} {
		if _, err := parseLinkerPlan(text); err == nil {
			t.Fatalf("accepted unsafe plan %q", text)
		}
	}
}

func TestRustMutationsRefuseDevelopmentAuthority(t *testing.T) {
	t.Setenv("FLUXO_ENV", "dev")
	if err := requireInstalledPanel(t.Context()); err == nil {
		t.Fatal("development authority accepted")
	}
}

func TestCommittedRustRetirementResumesWithoutReceipt(t *testing.T) {
	expected := laravelrust.Identity{Device: 1, Inode: 2, ReceiptInode: 3}
	order := []string{}
	inspect := func() (laravelrust.Identity, error) { order = append(order, "inspect"); return expected, nil }
	failedCommit := func() error { order = append(order, "commit"); return errors.New("journal unavailable") }
	remove := func() error { order = append(order, "remove"); return nil }
	if err := retireReviewedTree(expected, "claimed", inspect, failedCommit, remove); err == nil || !reflect.DeepEqual(order, []string{"inspect", "commit"}) {
		t.Fatalf("cleanup started before durable retirement: %v, %v", err, order)
	}
	order = nil
	if err := retireReviewedTree(expected, "retired", inspect, failedCommit, remove); err != nil || !reflect.DeepEqual(order, []string{"remove"}) {
		t.Fatalf("committed cleanup incorrectly needs old receipt %v, %v", err, order)
	}
	if err := retireReviewedTree(expected, "claimed", func() (laravelrust.Identity, error) {
		return laravelrust.Identity{Device: 1, Inode: 2, ReceiptInode: 9}, nil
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
