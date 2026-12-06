package database

import "context"

func absentRustToolchainSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name COLLATE NOCASE IN ('rust_toolchain_default','rust_site_compilers','rust_deployment_compilers','rust_toolchain_operations','rust_rollback_targets','rust_site_schedulers','rust_catalog','idx_rust_retained_deployments')").Scan(&count)
	return count == 0, err
}

func rustToolchainObject(name string) bool {
	switch name {
	case "rust_toolchain_default", "rust_site_compilers", "rust_deployment_compilers", "rust_toolchain_operations", "rust_rollback_targets", "rust_site_schedulers", "rust_catalog":
		return true
	default:
		return false
	}
}

const RustToolchainSchema = `
CREATE TABLE IF NOT EXISTS rust_toolchain_default (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    version TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rust_site_compilers (
    site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    previous_version TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS rust_deployment_compilers (
    deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    artifact_sha256 TEXT NOT NULL,
    framework_version TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rust_rollback_targets (
    deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES deployments(id) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE IF NOT EXISTS rust_site_schedulers (
    site_id INTEGER PRIMARY KEY REFERENCES sites(id) ON DELETE CASCADE,
    cron_id INTEGER NOT NULL UNIQUE REFERENCES crons(id) ON DELETE CASCADE,
    registration_id TEXT NOT NULL UNIQUE,
    published INTEGER NOT NULL DEFAULT 0 CHECK(published IN (0,1))
);
CREATE TABLE IF NOT EXISTS rust_catalog (
    singleton INTEGER PRIMARY KEY CHECK(singleton=1),
    latest TEXT NOT NULL,
    versions TEXT NOT NULL,
    checked_at INTEGER NOT NULL,
    warning TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rust_toolchain_operations (
    id TEXT PRIMARY KEY,
    plan_id TEXT NOT NULL UNIQUE,
    action TEXT NOT NULL,
    version TEXT NOT NULL,
    site_id INTEGER NOT NULL,
    status TEXT NOT NULL,
    message TEXT NOT NULL DEFAULT '',
    reviewed_identity TEXT NOT NULL,
    manifest_sha256 TEXT NOT NULL,
    phase TEXT NOT NULL DEFAULT 'claimed',
    stage_identity TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_rust_retained_deployments ON deployments(id) WHERE status IN ('success','running');
`
