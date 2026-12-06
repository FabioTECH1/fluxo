package laravelgo

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func TestNewGoSitePinsChosenReadyCompilerUnderBuildLock(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE go_site_compilers (
		site_id INTEGER PRIMARY KEY, selection TEXT NOT NULL, previous TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	// A configured or PATH default remains valid when the HTTP field is
	// omitted, alongside an explicitly chosen managed compiler.
	external := Selection{"go1.27.4", "configured", "/opt/fixture/go", "external-fixture"}
	alternate := Selection{"go1.27.3", "managed", "/opt/fixture/go1.27.3/bin/go", "managed-fixture"}
	unavailable := errors.New("managed fixture compiler unavailable")
	locked := false
	want := Selection{}
	siteID := 0
	lock := func(context.Context) (func(), error) {
		if locked {
			t.Fatal("build lock was acquired recursively")
		}
		locked = true
		return func() {
			// This is the first boundary at which a competing default change
			// or removal could acquire the build lock.
			saved, _, err := ReadSiteSelection(db, siteID)
			if want == (Selection{}) {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Errorf("refused choice changed the pin: %+v %v", saved, err)
				}
			} else if err != nil || saved != want {
				t.Errorf("build lock released before the exact site pin was visible: %+v %v", saved, err)
			}
			locked = false
		}, nil
	}
	probes := 0
	prepare := func(_ context.Context, _ *sql.DB, requested string) (Selection, error) {
		if !locked {
			t.Fatal("compiler was verified before taking the build lock")
		}
		probes++
		switch requested {
		case "":
			return external, nil
		case alternate.Version:
			return alternate, nil
		default:
			return Selection{}, unavailable
		}
	}
	for i, tc := range []struct {
		version string
		saved   Selection
	}{{"", external}, {alternate.Version, alternate}, {"go1.27.4294967295", Selection{}}, {"go1.27.03", Selection{}}} {
		siteID = i + 1
		if siteID == 4 {
			siteID = 3
		}
		want = tc.saved
		err := pinNewSite(t.Context(), db, siteID, tc.version, lock, prepare)
		if (err == nil) != (want != Selection{}) || locked {
			t.Fatalf("pin %q: %v (locked: %v)", tc.version, err, locked)
		}
	}
	if probes != 3 {
		t.Fatalf("malformed compiler reached readiness probe: %d probes", probes)
	}
	siteID, want = 1, external
	if err := pinNewSite(t.Context(), db, siteID, alternate.Version, lock, prepare); err == nil {
		t.Fatal("an existing site's compiler was overwritten")
	}
	if _, err := readyNewSiteCompiler(t.Context(), db, "go1.27.4294967295"); err == nil {
		t.Fatal("an explicit unavailable managed release passed real receipt validation")
	}
}
