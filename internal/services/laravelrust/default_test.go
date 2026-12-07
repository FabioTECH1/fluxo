package laravelrust

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func rustDefaultDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE rust_toolchain_default(singleton INTEGER PRIMARY KEY CHECK(singleton=1),version TEXT NOT NULL);
		CREATE TABLE rust_site_compilers(site_id INTEGER PRIMARY KEY,version TEXT NOT NULL,previous_version TEXT NOT NULL DEFAULT '');
		INSERT INTO rust_site_compilers(site_id,version,previous_version) VALUES(1,'1.98.0','1.97.0')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRustFirstInstallDefaultAndLaterInstallsPreserveSelection(t *testing.T) {
	db := rustDefaultDB(t)
	directory := t.TempDir()
	ready := false
	resolve := func() (string, error) {
		return defaultVersion(db, func() (string, error) { return "", nil }, func() (string, error) {
			return soleReadyVersionAt(directory, func(string) bool { return ready })
		})
	}
	want := func(expected string) {
		t.Helper()
		if got, err := resolve(); err != nil || got != expected {
			t.Fatalf("default = %q, %v; want %q", got, err, expected)
		}
	}
	want("")
	if err := os.Mkdir(filepath.Join(directory, "1.100.1"), 0755); err != nil {
		t.Fatal(err)
	}
	want("") // An incomplete or failed installation cannot become the default.
	ready = true
	want("1.100.1") // Also repairs the effective choice for older Runtime installs.
	var count int
	if err := db.QueryRow("SELECT count(*) FROM rust_toolchain_default").Scan(&count); err != nil || count != 0 {
		t.Fatalf("reading the effective default mutated the database: %d, %v", count, err)
	}
	first, err := resolve()
	if err != nil {
		t.Fatal(err)
	}
	if err := preserveDefault(db, first); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(directory, "1.101.0"), 0755); err != nil {
		t.Fatal(err)
	}
	want("1.100.1")
	if err := preserveDefault(db, "1.101.0"); err != nil {
		t.Fatal(err)
	}
	want("1.100.1") // Later publication or recovery must not replace the default.
	if _, err := db.Exec("UPDATE rust_toolchain_default SET version='1.101.0'"); err != nil {
		t.Fatal(err)
	}
	if err := preserveDefault(db, first); err != nil {
		t.Fatal(err)
	}
	want("1.101.0") // Explicit user choices win over automatic selection.
	var current, previous string
	if err := db.QueryRow("SELECT version,previous_version FROM rust_site_compilers WHERE site_id=1").Scan(&current, &previous); err != nil || current != "1.98.0" || previous != "1.97.0" {
		t.Fatalf("default election changed a site pin: %q, %q, %v", current, previous, err)
	}
}

func TestRustDefaultPrecedenceAndErrors(t *testing.T) {
	db := rustDefaultDB(t)
	sole := func() (string, error) { return "1.100.1", nil }
	bootstrap := func() (string, error) { return "1.99.0", nil }
	if got, err := defaultVersion(db, bootstrap, sole); err != nil || got != "1.99.0" {
		t.Fatalf("bootstrap default was replaced: %q, %v", got, err)
	}
	failure := errors.New("unsafe bootstrap selection")
	if _, err := defaultVersion(db, func() (string, error) { return "", failure }, sole); !errors.Is(err, failure) {
		t.Fatalf("bootstrap error was hidden: %v", err)
	}
	if err := preserveDefault(db, "1.98.0"); err != nil {
		t.Fatal(err)
	}
	unreachable := func() (string, error) { t.Fatal("explicit default must win even if it needs repair"); return "", nil }
	if got, err := defaultVersion(db, unreachable, unreachable); err != nil || got != "1.98.0" {
		t.Fatalf("explicit default changed: %q, %v", got, err)
	}
	db.Close()
	if _, err := defaultVersion(db, unreachable, unreachable); err == nil {
		t.Fatal("database error was treated as a missing default")
	}
}

func TestRustImplicitDefaultRequiresOneInstallationAndBoundedInventory(t *testing.T) {
	directory := t.TempDir()
	for _, name := range []string{".install-operation", ".bootstrap-stage.json", "1.100.1"} {
		if err := os.Mkdir(filepath.Join(directory, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := soleReadyVersionAt(directory, func(v string) bool { return v == "1.100.1" }); err != nil || got != "1.100.1" {
		t.Fatalf("non-version entries changed selection: %q, %v", got, err)
	}
	if err := os.Mkdir(filepath.Join(directory, "1.99.0"), 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := soleReadyVersionAt(directory, func(string) bool { t.Fatal("ambiguous versions must not be ranked by readiness"); return true }); err != nil || got != "" {
		t.Fatalf("chose between multiple versions: %q, %v", got, err)
	}
	for i := 0; i < 510; i++ {
		if err := os.Mkdir(filepath.Join(directory, fmt.Sprintf(".extra-%d", i)), 0755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := soleReadyVersionAt(directory, func(string) bool { return true }); err == nil {
		t.Fatal("unbounded compiler inventory was accepted")
	}
}
