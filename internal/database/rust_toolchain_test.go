package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRustSchemaAddsStorageWithoutChangingExistingSites(t *testing.T) {
	path := publishedPreGoDatabase(t)
	old, err := sql.Open("sqlite", baseConnectionString(path, "rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := old.Exec(GoToolchainSchema); err != nil {
		t.Fatal(err)
	}
	before := preservedPreGoRows(t, old)
	old.Close()
	if err := InitBaseDB(path); err != nil {
		t.Fatal(err)
	}
	if after := preservedPreGoRows(t, DB); !reflect.DeepEqual(before, after) {
		t.Fatal("existing site state changed during Rust schema adoption")
	}
	if missing, err := absentRustToolchainSchema(context.Background(), DB); err != nil || missing {
		t.Fatalf("missing Rust toolchain schema: %v, %v", missing, err)
	}
}

func TestRustSchemaRejectsLostDataForExistingRustSites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	if err := InitBaseDB(path); err != nil {
		t.Fatal(err)
	}
	defer DB.Close()
	if _, err := DB.Exec(`INSERT INTO sites(id,domain,path,app_type) VALUES(1,'rust.test','/home/fluxo/rust.test','laravel-rust');
		DROP TABLE rust_deployment_compilers; DROP TABLE rust_site_compilers; DROP TABLE rust_toolchain_default; DROP TABLE rust_toolchain_operations;`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCurrentSchema(context.Background(), DB); err == nil {
		t.Fatal("lost Rust compiler state was accepted")
	}
}
