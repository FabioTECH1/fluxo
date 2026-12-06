package maintenancetask

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestRustPackageCustodyReconcilesSQLAndGuardedCleanup(t *testing.T) {
	ctx := context.Background()
	database := filepath.Join(t.TempDir(), "panel.db")
	db, err := sql.Open("sqlite", database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE crons(id INTEGER PRIMARY KEY,site_id INTEGER,name TEXT,expression TEXT,command TEXT,user TEXT)"); err != nil {
		t.Fatal(err)
	}
	dbExec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Same display name as the old cleanup has no authority.
	dbExec("INSERT INTO crons VALUES(2,0,'Package cleanup','0 0 * * *','echo ordinary','fluxo')")
	pinned := filepath.Join(stateRoot, "helpers", strings.Repeat("a", 64))
	old := filepath.Join(stateRoot, "helpers", strings.Repeat("b", 64))
	current := func() (string, error) { return filepath.Base(pinned), nil }
	var verification, retirement int
	var receiptErr error
	check := func(j journal) error {
		return checkCleanupCustody(ctx, db, database, j, current, func(context.Context, registration) error {
			verification++
			return receiptErr
		}, func(context.Context, registration) error {
			retirement++
			return receiptErr
		})
	}
	if err := check(journal{}); err != nil {
		t.Fatalf("ordinary cron blocked: %v", err)
	}
	dbExec("INSERT INTO crons VALUES(3,0,'Package cleanup','0 0 * * *',?,'root')", PackageCleanupCommand)
	if err := check(journal{}); err == nil {
		t.Fatal("qualifying SQL-only raw cleanup was admitted")
	}
	c, ok := Qualify(3, 0, "0 0 * * *", PackageCleanupCommand, "root")
	if !ok {
		t.Fatal("obsolete cleanup contract fixture")
	}
	r := registration{Contract: c, Database: database, Helper: old, Enabled: true, Published: true, Received: true}
	j := journal{Entries: map[int]registration{3: r}}
	if err := check(j); err == nil || !strings.Contains(err.Error(), "execution-compatibility") || verification != 0 {
		t.Fatalf("enabled older helper reached publication verification: %v", err)
	}
	r.Helper, r.Received = pinned, false
	j.Entries[3] = r
	if err := check(j); err == nil || verification != 0 {
		t.Fatalf("unacknowledged current helper admitted: %v", err)
	}
	r.Received, r.Published = true, false
	j.Entries[3] = r
	if err := check(j); err == nil || verification != 0 {
		t.Fatalf("unpublished current helper admitted: %v", err)
	}
	r.Published = true
	j.Entries[3] = r
	receiptErr = errors.New("actual guarded trigger changed")
	if err := check(j); !errors.Is(err, receiptErr) || verification != 1 {
		t.Fatalf("bad ack or trigger did not propagate: %v", err)
	}
	receiptErr = nil
	if err := check(j); err != nil || verification != 2 {
		t.Fatalf("matching current guarded helper refused: %v", err)
	}
	r.RefreshFrom = &helperRefresh{Helper: old}
	j.Entries[3] = r
	if err := check(j); err == nil {
		t.Fatal("unverified helper lineage was admitted")
	}
	r.RefreshFrom = nil
	j.Entries[3] = r
	dbExec("DELETE FROM crons WHERE id=3")
	if err := check(j); err == nil {
		t.Fatal("enabled journal-only cleanup was admitted")
	}
	r.Enabled, r.Helper = false, old
	j.Entries[3] = r
	if err := check(j); err != nil || retirement != 1 {
		t.Fatalf("retained settled retirement must be allowed without a SQL row: %v", err)
	}
	dbExec("INSERT INTO crons VALUES(3,0,'Unrelated','0 0 * * *','echo ordinary','fluxo')")
	if err := check(j); err == nil || retirement != 1 {
		t.Fatalf("reused cron ID crossed the retirement boundary: %v", err)
	}
}

func TestRustPackageCustodyDetectsOrphanRawCleanupTrigger(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "fluxo-cron-3")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	check := func() error {
		return checkRawCleanupTriggers(ctx, dir, func(path string, _ int64) ([]byte, error) {
			return os.ReadFile(path)
		})
	}
	c, _ := Qualify(3, 0, "0 0 * * *", PackageCleanupCommand, "root")
	write(LegacyContent(c))
	if err := check(); err == nil || !strings.Contains(err.Error(), "raw package cleanup") {
		t.Fatalf("orphaned legacy trigger was allowed: %v", err)
	}
	write(cronContent(registration{Contract: c}))
	if err := check(); err != nil {
		t.Fatalf("guarded command itself must not look like raw cleanup: %v", err)
	}
	alias := filepath.Join(t.TempDir(), "linked-cron-directory")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	if err := checkRawCleanupTriggers(ctx, alias, func(path string, _ int64) ([]byte, error) {
		return os.ReadFile(path)
	}); err == nil {
		t.Fatal("indirect cron directory was accepted")
	}
}
