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

func TestMixedCasePartialRustSchemaIsNotAdopted(t *testing.T) {
	path := publishedPreGoDatabase(t)
	db, err := sql.Open("sqlite", baseConnectionString(path, "rwc"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE RUST_TOOLCHAIN_DEFAULT(legacy TEXT)"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := InitBaseDB(path); err == nil {
		t.Fatal("partial Rust extension adopted")
	}
	db, err = sql.Open("sqlite", baseConnectionString(path, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='rust_site_compilers'").Scan(&count); err != nil || count != 0 {
		t.Fatal("refusal wrote sibling Rust tables")
	}
}

func TestRustOnlyIndexPreventsLossyLegacyAdoption(t *testing.T) {
	for _, damaged := range []bool{true, false} {
		t.Run(map[bool]string{true: "index without tables", false: "tables without derived index"}[damaged], func(t *testing.T) {
			path := publishedPreGoDatabase(t)
			db, err := sql.Open("sqlite", baseConnectionString(path, "rwc"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(RustToolchainSchema); err != nil {
				t.Fatal(err)
			}
			if damaged {
				_, err = db.Exec(`INSERT INTO rust_toolchain_default VALUES(1,'1.100.1');
DROP TABLE rust_site_schedulers; DROP TABLE rust_rollback_targets; DROP TABLE rust_deployment_compilers;
DROP TABLE rust_site_compilers; DROP TABLE rust_toolchain_operations; DROP TABLE rust_toolchain_default; DROP TABLE rust_catalog;`)
			} else {
				_, err = db.Exec("DROP INDEX idx_rust_retained_deployments")
			}
			if err != nil {
				t.Fatal(err)
			}
			db.Close()
			err = InitBaseDB(path)
			if damaged {
				if err == nil {
					t.Fatal("index-only Rust history was silently recreated")
				}
				db, err = sql.Open("sqlite", baseConnectionString(path, "ro"))
				if err != nil {
					t.Fatal(err)
				}
				defer db.Close()
				var count int
				if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE name='rust_toolchain_default'").Scan(&count); err != nil || count != 0 {
					t.Fatal("refusal wrote empty Rust history")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer DB.Close()
				if err := ValidateCurrentSchema(t.Context(), DB); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
