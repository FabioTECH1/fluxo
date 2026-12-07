package database

import "context"

// Old installations have neither object. A partially restored deployment
// binding is evidence loss and must not be silently filled with empty tables.
func absentGoDeploymentSchema(ctx context.Context, q SchemaQueryer) (bool, error) {
	var count int
	err := q.QueryRowContext(ctx, "SELECT count(*) FROM sqlite_master WHERE name COLLATE NOCASE IN ('go_deployment_selections','go_rollback_targets')").Scan(&count)
	return count == 0, err
}

func goDeploymentObject(name string) bool {
	return name == "go_deployment_selections" || name == "go_rollback_targets"
}

const GoDeploymentSchema = `
CREATE TABLE IF NOT EXISTS go_deployment_selections (
    deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    selection TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS go_rollback_targets (
    deployment_id INTEGER PRIMARY KEY REFERENCES deployments(id) ON DELETE CASCADE,
    target_id INTEGER NOT NULL REFERENCES deployments(id) DEFERRABLE INITIALLY DEFERRED
);
`
