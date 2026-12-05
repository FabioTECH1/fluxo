package database

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func publishedPreGoDatabase(t *testing.T) string {
	t.Helper()
	previous := DB
	t.Cleanup(func() {
		if DB != nil && DB != previous {
			DB.Close()
		}
		DB = previous
	})
	path := filepath.Join(t.TempDir(), "published.db")
	db, err := sql.Open("sqlite", baseConnectionString(path, "rwc"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	fixture, err := os.ReadFile("testdata/published-v0.4.61-schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(string(fixture)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`
		INSERT INTO system_metadata(key,value) VALUES('installation_id','0123456789abcdef0123456789abcdef');
		INSERT INTO users(id,username,token_hash,github_pat) VALUES(7,'admin','retained-token-hash','retained-credential');
		INSERT INTO sites(id,domain,path,app_type,php_version,deploy_script) VALUES
		 (42,'php.test','/home/fluxo/php.test','laravel','8.4','echo custom PHP deployment'),
		 (43,'node.test','/home/fluxo/node.test','nodejs','','echo custom Node deployment'),
		 (44,'python.test','/home/fluxo/python.test','python','','echo custom Python deployment');
		INSERT INTO deployments(id,site_id,status,output) VALUES(51,42,'success','retained deployment output');
		INSERT INTO commands(id,site_id,command,output) VALUES(61,43,'echo retained','retained command output');
		INSERT INTO crons(id,site_id,expression,command) VALUES(71,42,'* * * * *','php artisan schedule:run');
		INSERT INTO daemons(id,site_id,command,directory) VALUES(17,42,'php artisan queue:work','/home/fluxo/php.test');
		INSERT INTO laravel_queue_workers(site_id,daemon_id,enabled) VALUES(42,17,1);
	`); err != nil {
		t.Fatal(err)
	}
	return path
}

func preservedPreGoRows(t *testing.T, db *sql.DB) [][]string {
	t.Helper()
	queries := []string{
		"SELECT value FROM system_metadata WHERE key='installation_id'",
		"SELECT username,token_hash,github_pat FROM users WHERE id=7",
		"SELECT domain,path,app_type,php_version,deploy_script FROM sites WHERE id IN (42,43,44) ORDER BY id",
		"SELECT status,output FROM deployments WHERE id=51",
		"SELECT command,output FROM commands WHERE id=61",
		"SELECT expression,command FROM crons WHERE id=71",
		"SELECT command,directory FROM daemons WHERE id=17",
		"SELECT daemon_id,enabled,connection,queues FROM laravel_queue_workers WHERE site_id=42",
	}
	var result [][]string
	for _, query := range queries {
		// Read original columns so nullable additive fields cannot conceal
		// changes to existing application data.
		rows, err := db.Query(query)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			values := make([]string, len(columns))
			dest := make([]any, len(columns))
			for i := range values {
				dest[i] = &values[i]
			}
			if err := rows.Scan(dest...); err != nil {
				t.Fatal(err)
			}
			result = append(result, values)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		rows.Close()
	}
	return result
}

func TestGoToolchainUpgradeFromPublishedV0461(t *testing.T) {
	path := publishedPreGoDatabase(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ro, err := sql.Open("sqlite", baseConnectionString(path, "ro"))
	if err != nil {
		t.Fatal(err)
	}
	want := preservedPreGoRows(t, ro)
	for _, collect := range []bool{false, true} {
		if err := ValidateCurrentSchemaMode(context.Background(), ro, collect); err != nil {
			t.Fatalf("published v0.4.61 preflight refused: %v", err)
		}
	}
	ro.Close()
	after, err := os.ReadFile(path)
	if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
		t.Fatal("read-only admission changed the old database", err)
	}
	for pass := range 2 {
		if err := InitBaseDB(path); err != nil {
			t.Fatal("additive upgrade failed", err)
		}
		if got := preservedPreGoRows(t, DB); !reflect.DeepEqual(got, want) {
			t.Fatal("upgrade changed existing application data", got, want)
		}
		if err := ValidateCurrentSchema(context.Background(), DB); err != nil {
			t.Fatal("migrated schema is not canonical", err)
		}
		var n int
		if err := DB.QueryRow("SELECT count(*) FROM sqlite_master WHERE name LIKE 'go_%'").Scan(&n); err != nil || n != 7 {
			t.Fatal("complete Go schema was not initialized", n, err)
		}
		if pass == 0 {
			if _, err := DB.Exec(`
				INSERT INTO sites(id,domain,path,app_type) VALUES(45,'go.test','/home/fluxo/go.test','laravel-go');
				INSERT INTO go_toolchain_default(id,version,previous) VALUES(1,'go1.27.4','go1.27.3');
				INSERT INTO go_site_compilers(site_id,selection,previous) VALUES(45,'retained-selection','retained-recovery');
				INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at) VALUES('one','request-one','plan-one','running',1);
			`); err != nil {
				t.Fatal(err)
			}
			if _, err := DB.Exec("INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at) VALUES('two','request-two','plan-two','running',2)"); err == nil {
				t.Fatal("migrated operation index admitted two running operations")
			}
		}
		var version, previous, selection, recovery, operation string
		if err := DB.QueryRow("SELECT version,previous FROM go_toolchain_default WHERE id=1").Scan(&version, &previous); err != nil {
			t.Fatal(err)
		}
		if err := DB.QueryRow("SELECT selection,previous FROM go_site_compilers WHERE site_id=45").Scan(&selection, &recovery); err != nil {
			t.Fatal(err)
		}
		if err := DB.QueryRow("SELECT status FROM go_toolchain_operations WHERE id='one'").Scan(&operation); err != nil {
			t.Fatal(err)
		}
		if version != "go1.27.4" || previous != "go1.27.3" || selection != "retained-selection" || recovery != "retained-recovery" || operation != "running" {
			t.Fatal("reopen changed compiler or operation recovery state")
		}
		DB.Close()
	}
}

func TestGoToolchainPartialSchemaRefusesWithoutRepair(t *testing.T) {
	for _, change := range []string{
		"DROP TABLE go_toolchain_default",
		"DROP TABLE go_site_compilers",
		"DROP TABLE go_deployment_compilers",
		"DROP TABLE go_toolchain_snapshots",
		"DROP TABLE go_toolchain_plans",
		"DROP TABLE go_toolchain_operations",
		"DROP INDEX go_toolchain_single_operation",
		"DROP INDEX go_toolchain_single_operation; CREATE UNIQUE INDEX go_toolchain_single_operation ON go_toolchain_operations((1)) WHERE status='queued'",
	} {
		t.Run(change, func(t *testing.T) {
			path := baseDB(t)
			if _, err := DB.Exec(change); err != nil {
				t.Fatal(err)
			}
			DB.Close()
			before, _ := os.ReadFile(path)
			if err := InitBaseDB(path); err == nil {
				t.Fatal("damaged Go schema was repaired or admitted")
			}
			after, err := os.ReadFile(path)
			if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
				t.Fatal("refused database was changed", err)
			}
		})
	}
}

func TestGoToolchainAbsentSchemaDoesNotRecreateLostState(t *testing.T) {
	for _, change := range []string{
		"UPDATE sites SET app_type='laravel-go' WHERE id=42",
		"CREATE INDEX go_toolchain_single_operation ON users(username)",
		"CREATE TABLE GO_TOOLCHAIN_DEFAULT(id INTEGER)",
		"CREATE INDEX GO_TOOLCHAIN_SINGLE_OPERATION ON users(username)",
	} {
		t.Run(change, func(t *testing.T) {
			path := publishedPreGoDatabase(t)
			db, err := sql.Open("sqlite", baseConnectionString(path, "rw"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(change); err != nil {
				t.Fatal(err)
			}
			db.Close()
			before, _ := os.ReadFile(path)
			if err := InitBaseDB(path); err == nil {
				t.Fatal("unknown existing Go state was reconstructed")
			}
			after, err := os.ReadFile(path)
			if err != nil || sha256.Sum256(before) != sha256.Sum256(after) {
				t.Fatal("refused database was changed", err)
			}
		})
	}
}
