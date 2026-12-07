package database

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestGoDeploymentSchemaAdoptsVersionOnlyHistoryAdditively(t *testing.T) {
	previous := DB
	t.Cleanup(func() {
		if DB != nil && DB != previous {
			DB.Close()
		}
		DB = previous
	})
	path := filepath.Join(t.TempDir(), "panel.db")
	if err := InitBaseDB(path); err != nil {
		t.Fatal(err)
	}
	if _, err := DB.Exec(`INSERT INTO sites(id,domain,path,app_type) VALUES(1,'go.test','/home/fluxo/go.test','laravel-go');
 INSERT INTO deployments(id,site_id,status,commit_hash) VALUES(1,1,'success','retained');
 INSERT INTO go_deployment_compilers(deployment_id,version,verified) VALUES(1,'go1.27.3',1);
 DROP TABLE go_rollback_targets;DROP TABLE go_deployment_selections;`); err != nil {
		t.Fatal(err)
	}
	if err := ValidateCurrentSchema(context.Background(), DB); err != nil {
		t.Fatal("supported older Go schema refused", err)
	}
	DB.Close()
	if err := InitBaseDB(path); err != nil {
		t.Fatal(err)
	}
	var version string
	if err := DB.QueryRow("SELECT version FROM go_deployment_compilers WHERE deployment_id=1").Scan(&version); err != nil || version != "go1.27.3" {
		t.Fatal("old compiler history changed")
	}
	var count int
	if err := DB.QueryRow("SELECT COUNT(*) FROM go_deployment_selections").Scan(&count); err != nil || count != 0 {
		t.Fatal("old exact identity was invented")
	}
}

func TestGoDeploymentSchemaPartialOrModifiedStorageRefuses(t *testing.T) {
	for _, statement := range []string{"DROP TABLE go_rollback_targets", "DROP TABLE go_deployment_selections", "ALTER TABLE go_rollback_targets RENAME TO damaged;CREATE TABLE go_rollback_targets(deployment_id INTEGER PRIMARY KEY,target_id TEXT)"} {
		t.Run(statement, func(t *testing.T) {
			db, err := sql.Open("sqlite", ":memory:")
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(CurrentSchemaSQL() + "INSERT INTO system_metadata(key,value) VALUES('installation_id','0123456789abcdef0123456789abcdef')"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
			if err := ValidateCurrentSchema(context.Background(), db); err == nil {
				t.Fatal("partial deployment bindings were treated as a predecessor")
			}
		})
	}
}
