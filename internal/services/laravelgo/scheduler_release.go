package laravelgo

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

var managedReleaseID = regexp.MustCompile(`^[0-9]{14}-[1-9][0-9]*$`)

func SchedulerPath(sitePath string) string {
	return filepath.Join(sitePath, ".fluxo-go", "scheduler-current")
}

func CompilerHasAcceptedScheduler(ctx context.Context, db *sql.DB, version string) (bool, error) {
	rows, err := db.QueryContext(ctx, "SELECT id,path FROM sites WHERE app_type='laravel-go'")
	if err != nil {
		return false, err
	}
	type site struct {
		id   int
		path string
	}
	var sites []site
	for rows.Next() {
		var s site
		if err := rows.Scan(&s.id, &s.path); err != nil {
			rows.Close()
			return false, err
		}
		sites = append(sites, s)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false, err
	}
	for _, s := range sites {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		target, err := AcceptedSchedulerRelease(s.path)
		if err != nil {
			return false, err
		}
		if target == "" {
			continue
		}
		_, value, _ := strings.Cut(filepath.Base(target), "-")
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			return false, err
		}
		var compiler string
		if err := db.QueryRowContext(ctx, `SELECT c.version FROM go_deployment_compilers c
			JOIN deployments d ON d.id=c.deployment_id WHERE d.id=? AND d.site_id=? AND c.verified=1`, id, s.id).Scan(&compiler); err != nil {
			return false, errors.New("the Go Scheduler accepted release lost its compiler history; restore it before removing compilers")
		}
		if compiler == version {
			return true, nil
		}
	}
	return false, nil
}

func LegacySchedulerCommand(sitePath string) string {
	path := RuntimePath(sitePath)
	return "/usr/bin/env APP_BASE_PATH=" + path + " " + filepath.Join(path, "app") + " schedule:run"
}

// AcceptedSchedulerRelease is independently selected from the provisional web
// current pointer. Unknown paths and missing or replaced release files refuse.
func AcceptedSchedulerRelease(sitePath string) (string, error) {
	target, err := os.Readlink(SchedulerPath(sitePath))
	if os.IsNotExist(err) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	id := filepath.Base(target)
	if target != "releases/"+id || !managedReleaseID.MatchString(id) {
		return "", errors.New("Go Scheduler has an invalid accepted release")
	}
	root, err := os.OpenRoot(sitePath)
	if err != nil {
		return "", err
	}
	defer root.Close()
	for _, name := range []string{".fluxo-go", ".fluxo-go/releases", ".fluxo-go/" + target} {
		info, err := root.Lstat(name)
		if err != nil || !info.IsDir() {
			return "", errors.New("Go Scheduler accepted release directory is missing or replaced")
		}
	}
	info, err := root.Lstat(".fluxo-go/" + target + "/app")
	if err != nil || !info.Mode().IsRegular() {
		return "", errors.New("Go Scheduler accepted app is missing or replaced")
	}
	return target, nil
}

const AcceptSchedulerRelease = `set -Eeuo pipefail
cd "$FLUXO_SITE_PATH/.fluxo-go"
test "$(readlink current)" = "releases/$FLUXO_RELEASE_ID"
test -f "releases/$FLUXO_RELEASE_ID/app"
ln -s "releases/$FLUXO_RELEASE_ID" ".scheduler-$FLUXO_RELEASE_ID"
mv -Tf ".scheduler-$FLUXO_RELEASE_ID" scheduler-current
`

const RestoreSchedulerRelease = `set -Eeuo pipefail
cd "$FLUXO_SITE_PATH/.fluxo-go"
if [ -n "$FLUXO_GO_SCHEDULER_PREVIOUS_RELEASE" ]; then
  test -f "$FLUXO_GO_SCHEDULER_PREVIOUS_RELEASE/app"
  ln -s "$FLUXO_GO_SCHEDULER_PREVIOUS_RELEASE" ".scheduler-restore-$FLUXO_RELEASE_ID"
  mv -Tf ".scheduler-restore-$FLUXO_RELEASE_ID" scheduler-current
else
  rm -f scheduler-current
fi
`
