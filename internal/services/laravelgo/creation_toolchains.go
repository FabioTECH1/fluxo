package laravelgo

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"fluxo/internal/services/gotoolchain"
)

type CreationCompiler struct {
	Version string `json:"version"`
	Source  string `json:"source"`
	Default bool   `json:"default"`
	Ready   bool   `json:"ready"`
}

type CreationToolchains struct {
	ToolchainStatus
	CreateEnabled bool               `json:"create_enabled"`
	Compilers     []CreationCompiler `json:"compilers"`
}

// InspectCreationToolchains is an explicit create-dialog read. General runtime
// status polling does not rehash or execute every installed compiler.
func InspectCreationToolchains(ctx context.Context, db *sql.DB) (CreationToolchains, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	status := CreationToolchains{ToolchainStatus: InspectToolchain(ctx, db), CreateEnabled: Enabled(), Compilers: []CreationCompiler{}}
	if !status.CreateEnabled {
		return status, nil
	}
	installed, err := gotoolchain.InstalledVersions()
	if err != nil {
		return status, err
	}
	if len(installed) > 32 {
		return status, errors.New("too many Go compiler versions to check for site creation")
	}
	selected, _ := DefaultSelection(ctx, db)
	status.Compilers, err = creationCompilerChoices(ctx, installed, selected, func(ctx context.Context, choice Selection) bool {
		info, err := os.Stat(choice.Compiler)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 || choice.Validate() != nil || ctx.Err() != nil {
			return false
		}
		parts := strings.Fields(probeTool(ctx, buildTools().Path, choice.Compiler, "version"))
		return len(parts) == 4 && parts[0] == "go" && parts[1] == "version" &&
			parts[2] == choice.Version && parts[3] == "linux/"+runtime.GOARCH && ctx.Err() == nil
	})
	return status, err
}

func creationCompilerChoices(ctx context.Context, installed []gotoolchain.Installed, selected Selection, ready func(context.Context, Selection) bool) ([]CreationCompiler, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	choices := []CreationCompiler{}
	if selected.Version != "" && selected.Source != "managed" && selected.Source != "unconfigured" {
		choices = append(choices, CreationCompiler{selected.Version, selected.Source, true, ready(ctx, selected)})
	}
	for _, item := range installed {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		choice := CreationCompiler{Version: item.Release.Version, Source: "managed", Default: selected.Source == "managed" && selected.Version == item.Release.Version}
		if !item.NeedsAttention {
			compiler := Selection{Version: item.Release.Version, Source: "managed", Compiler: gotoolchain.Compiler(item.Release.Version), SHA256: item.CompilerSHA256}
			choice.Ready = ready(ctx, compiler)
		}
		choices = append(choices, choice)
	}
	return choices, ctx.Err()
}
