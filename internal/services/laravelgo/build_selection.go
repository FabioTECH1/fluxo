package laravelgo

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"fluxo/internal/services/gotoolchain"
)

// Selection binds the exact root-owned executable and observed version. An
// unavailable selection is persisted for a previously unconfigured site so
// installing another compiler cannot silently give that site a new selection.
type Selection struct {
	Version  string `json:"version,omitempty"`
	Source   string `json:"source"`
	Compiler string `json:"compiler,omitempty"`
	SHA256   string `json:"sha256,omitempty"`
}

var Unconfigured = Selection{Source: "unconfigured"}

func panelTools(db *sql.DB) (toolsSettings, error) {
	tools := buildTools()
	if _, explicit := os.LookupEnv("FLUXO_EXPERIMENTAL_LARAVEL_GO"); explicit {
		return tools, nil
	}
	var version string
	err := db.QueryRow("SELECT version FROM go_toolchain_default WHERE id=1").Scan(&version)
	if errors.Is(err, sql.ErrNoRows) {
		return tools, nil
	}
	if err != nil {
		return toolsSettings{}, err
	}
	if !gotoolchain.CompatibleVersion(version) {
		return toolsSettings{}, errors.New("the default Go compiler selection needs review")
	}
	tools.Compiler, tools.Source, tools.Enabled = gotoolchain.Compiler(version), "managed", true
	return tools, nil
}

func InspectToolchain(ctx context.Context, db *sql.DB) ToolchainStatus {
	tools, err := panelTools(db)
	if err != nil {
		return ToolchainStatus{GoSource: "path"}
	}
	return inspectTools(ctx, tools)
}

func ValidateBuildTools(ctx context.Context, db *sql.DB) error {
	status := InspectToolchain(ctx, db)
	if !status.Enabled {
		return errors.New("Laravel Go is disabled. Check Runtime > Go.")
	}
	return status.compilerProblem()
}

// ConfiguresCompiler also checks the operator configuration when the database
// is currently selecting a different new-site default.
func ConfiguresCompiler(filename string) bool {
	compiler := buildTools().Compiler
	if !filepath.IsAbs(compiler) {
		var err error
		compiler, err = exec.LookPath(compiler)
		if err != nil {
			return false
		}
	}
	resolved, err := filepath.EvalSymlinks(compiler)
	return err == nil && resolved == filename
}

func DefaultSelection(ctx context.Context, db *sql.DB) (Selection, error) {
	tools, err := panelTools(db)
	if err != nil {
		return Selection{}, err
	}
	if !tools.Enabled {
		return Unconfigured, nil
	}
	binary := tools.Compiler
	if !filepath.IsAbs(binary) {
		path, err := exec.LookPath(binary)
		if err != nil {
			return Selection{}, err
		}
		binary = path
	}
	absolute, err := filepath.EvalSymlinks(binary)
	if err != nil || !protectedPath(absolute, false) {
		return Selection{}, errors.New("the configured Go executable must have a protected root-owned path")
	}
	if tools.Source == "managed" {
		release := filepath.Base(filepath.Dir(filepath.Dir(absolute)))
		return ManagedSelection(release)
	}
	out := strings.Fields(probeTool(ctx, tools.Path, absolute, "version"))
	if len(out) != 4 || out[0] != "go" || out[1] != "version" ||
		!gotoolchain.CompatibleVersion(out[2]) || out[3] != "linux/"+runtime.GOARCH {
		return Selection{}, errors.New("the configured compiler must be native Go 1.27.x")
	}
	hash, err := gotoolchain.CompilerHash(absolute)
	return Selection{Version: out[2], Source: tools.Source, Compiler: absolute, SHA256: hash}, err
}

func ManagedSelection(version string) (Selection, error) {
	installed, err := gotoolchain.ReadInstalled(version)
	if err != nil {
		return Selection{}, err
	}
	return Selection{Version: version, Source: "managed", Compiler: gotoolchain.Compiler(version), SHA256: installed.CompilerSHA256}, nil
}

func (s Selection) Validate() error {
	if !gotoolchain.CompatibleVersion(s.Version) || !protectedPath(s.Compiler, false) {
		return errors.New("select a verified Go compiler for this site under Runtime > Go")
	}
	digest, err := gotoolchain.CompilerHash(s.Compiler)
	if err != nil || digest != s.SHA256 {
		return errors.New("the pinned Go compiler has changed; review the compiler under Runtime > Go")
	}
	if s.Source == "managed" {
		resolved, err := ManagedSelection(s.Version)
		if err != nil || s != resolved {
			return errors.New("the pinned managed Go compiler could not be verified")
		}
	}
	return nil
}

func ReadSiteSelection(db *sql.DB, siteID int) (current Selection, previous Selection, err error) {
	var currentJSON, previousJSON string
	err = db.QueryRow("SELECT selection, previous FROM go_site_compilers WHERE site_id=?", siteID).Scan(&currentJSON, &previousJSON)
	if err != nil {
		return current, previous, err
	}
	if err = json.Unmarshal([]byte(currentJSON), &current); err != nil {
		return current, previous, err
	}
	if previousJSON != "" {
		err = json.Unmarshal([]byte(previousJSON), &previous)
	}
	return current, previous, err
}

func PinSite(ctx context.Context, db *sql.DB, siteID int, sitePath string) (Selection, error) {
	selected, _, err := ReadSiteSelection(db, siteID)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return selected, err
	}
	selected, err = DefaultSelection(ctx, db)
	if err != nil {
		return selected, err
	}
	selected = ExistingSelection(selected, sitePath)
	if err := SaveInitialSelection(db, siteID, selected); err != nil {
		return Selection{}, err
	}
	selected, _, err = ReadSiteSelection(db, siteID)
	return selected, err
}

func ExistingSelection(selected Selection, sitePath string) Selection {
	if deployed := ArtifactCompiler(filepath.Join(RuntimePath(sitePath), "app")); deployed != "" && deployed != selected.Version {
		// For records from before compiler pinning, the live build is evidence
		// of the previous version. An unavailable version must be reviewed.
		var err error
		if selected, err = ManagedSelection(deployed); err != nil {
			selected = Unconfigured
		}
	}
	return selected
}

func SaveInitialSelection(db *sql.DB, siteID int, selected Selection) error {
	raw, err := json.Marshal(selected)
	if err != nil {
		return err
	}
	_, err = db.Exec("INSERT INTO go_site_compilers(site_id,selection) VALUES(?,?) ON CONFLICT(site_id) DO NOTHING", siteID, string(raw))
	return err
}

func SwitchSelection(db interface {
	Exec(string, ...any) (sql.Result, error)
}, siteID int, before, selected Selection) error {
	if err := selected.Validate(); err != nil {
		return err
	}
	old, err := json.Marshal(before)
	if err != nil {
		return err
	}
	next, err := json.Marshal(selected)
	if err != nil {
		return err
	}
	result, err := db.Exec(`UPDATE go_site_compilers SET selection=?,
		previous=CASE WHEN selection=? THEN previous ELSE selection END
		WHERE site_id=? AND selection=?`, string(next), string(next), siteID, string(old))
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("site compiler selection changed; review a fresh plan")
	}
	return err
}

func (s Selection) BuildPath(ctx context.Context) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	tools := buildTools()
	tools.Enabled, tools.Compiler, tools.Source = true, s.Compiler, s.Source
	if err := inspectTools(ctx, tools).compilerProblem(); err != nil {
		return "", err
	}
	return tools.Path, nil
}

func RecordCompiler(db *sql.DB, deploymentID int64, selected string) error {
	if !gotoolchain.CompatibleVersion(selected) {
		return fmt.Errorf("invalid deployment Go compiler %q", selected)
	}
	_, err := db.Exec("INSERT INTO go_deployment_compilers(deployment_id,version) VALUES(?,?)", deploymentID, selected)
	return err
}

func RecordVerifiedCompiler(db *sql.DB, deploymentID int64, selected string) error {
	result, err := db.Exec("UPDATE go_deployment_compilers SET verified=1 WHERE deployment_id=? AND version=?", deploymentID, selected)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("deployment Go compiler record is missing")
	}
	return err
}
