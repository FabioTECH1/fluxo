package database

import "context"

func absentRustToolchainSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name IN ('rust_toolchain_default','rust_site_compilers','rust_deployment_compilers','rust_toolchain_operations')").Scan(&count)
	return count == 0, err
}

func rustToolchainObject(name string) bool {
	switch name {
	case "rust_toolchain_default", "rust_site_compilers", "rust_deployment_compilers", "rust_toolchain_operations":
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
    version TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS rust_deployment_compilers (
    deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    artifact_sha256 TEXT NOT NULL,
    framework_version TEXT NOT NULL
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
    manifest_sha256 TEXT NOT NULL
);
`
