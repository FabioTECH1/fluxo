package database

import "context"

// A supported pre-Go base has none of this extension. Any surviving object
// means the whole extension must pass canonical validation; never repair a
// partially missing compiler history or operation lock.
func absentGoToolchainSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name COLLATE NOCASE IN (
		'go_toolchain_default','go_site_compilers','go_deployment_compilers',
		'go_toolchain_snapshots','go_toolchain_plans','go_toolchain_operations',
		'go_toolchain_single_operation','go_deployment_selections','go_rollback_targets'
	)`).Scan(&count)
	return count == 0, err
}

func goToolchainObject(name string) bool {
	switch name {
	case "go_toolchain_default", "go_site_compilers", "go_deployment_compilers",
		"go_toolchain_snapshots", "go_toolchain_plans", "go_toolchain_operations",
		"go_toolchain_single_operation":
		return true
	}
	return false
}

// GoToolchainSchema is additive for existing installations. The compiler
// selection is independent of PHP and Node settings and follows site deletion.
const GoToolchainSchema = `
	CREATE TABLE IF NOT EXISTS go_toolchain_default (
		id INTEGER PRIMARY KEY CHECK(id=1),
		version TEXT NOT NULL,
		previous TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS go_site_compilers (
		site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
		selection TEXT NOT NULL,
		previous TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE IF NOT EXISTS go_deployment_compilers (
		deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
		version TEXT NOT NULL,
		verified INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE IF NOT EXISTS go_toolchain_snapshots (
		id INTEGER PRIMARY KEY CHECK(id=1),
		checked_at INTEGER NOT NULL,
		attempted_at INTEGER NOT NULL,
		releases TEXT NOT NULL,
		error TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS go_toolchain_plans (
		id TEXT PRIMARY KEY,
		expires_at INTEGER NOT NULL,
		payload TEXT NOT NULL
	);
	CREATE TABLE IF NOT EXISTS go_toolchain_operations (
		id TEXT PRIMARY KEY,
		request_id TEXT NOT NULL UNIQUE,
		plan_id TEXT NOT NULL UNIQUE,
		status TEXT NOT NULL,
		error TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		completed_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE UNIQUE INDEX IF NOT EXISTS go_toolchain_single_operation
	ON go_toolchain_operations ((1)) WHERE status='running';
`
