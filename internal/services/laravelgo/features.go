package laravelgo

import (
	"bufio"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

const CommandListFile = ".fluxo-commands"

type Capabilities struct {
	Detected          bool
	InventoryRecorded bool
	Version           string
	Maintenance       bool
	QueueWorker       bool
	Scheduler         bool
}

// DetectCapabilities reads the console inventory captured by the managed
// deploy, so feature reads never execute application code.
func DetectCapabilities(release string) (Capabilities, error) {
	build := artifactBuildInfo(filepath.Join(release, "app"))
	if build == nil {
		return Capabilities{}, nil
	}
	version := frameworkVersion(build)
	if version == "" {
		return Capabilities{}, nil
	}
	result := Capabilities{Detected: true, Version: version}
	file, err := openArtifactFile(filepath.Join(release, CommandListFile))
	if errors.Is(err, os.ErrNotExist) {
		// Existing prototypes need a managed redeploy to record their inventory.
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer file.Close()
	const limit = 64 * 1024
	info, err := file.Stat()
	if err != nil || info.Size() > limit {
		return result, errors.New("invalid Laravel Go command inventory")
	}
	commands, err := parseCommandList(io.LimitReader(file, limit))
	if err != nil {
		return result, err
	}
	result.InventoryRecorded = true
	result.Maintenance = commands["down"] && commands["up"]
	result.QueueWorker = commands["queue:work"]
	result.Scheduler = commands["schedule:run"]
	return result, nil
}

// Do not follow a replaced final path or block opening a FIFO in the site tree.
func openArtifactFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		return nil, errors.New("Laravel Go artifact is not a regular file")
	}
	return file, nil
}

func parseCommandList(reader io.Reader) (map[string]bool, error) {
	scan := bufio.NewScanner(reader)
	if !scan.Scan() || strings.TrimSpace(scan.Text()) != "Laravel for Go" {
		return nil, errors.New("unrecognized Laravel Go console output")
	}
	commands := map[string]bool{}
	inList := false
	for scan.Scan() {
		line := scan.Text()
		if line == "Commands:" {
			inList = true
			continue
		}
		if !inList || !strings.HasPrefix(line, "  ") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			commands[fields[0]] = true
		}
	}
	if len(commands) == 0 {
		return nil, errors.New("Laravel Go console omitted its command inventory")
	}
	return commands, scan.Err()
}

func InMaintenance(sitePath string) bool {
	info, err := os.Stat(filepath.Join(RuntimePath(sitePath), "storage", "framework", "down"))
	return err == nil && info.Mode().IsRegular()
}

// CaptureCommands runs inside the existing unprivileged managed deploy. The
// per-candidate file is bounded and is switched with the runtime artifact.
const CaptureCommands = `
(
  cd "$FLUXO_ARTIFACT_PATH"
  ulimit -f 64
  APP_BASE_PATH="$FLUXO_ARTIFACT_PATH" NO_COLOR=1 timeout 15s ./app list > .fluxo-commands
)
if [ -n "${FLUXO_GO_HELPER:-}" ]; then
  "$FLUXO_GO_HELPER" laravel-go-capture-ssr "$FLUXO_SITE_PATH" "$FLUXO_ARTIFACT_PATH"
fi
`
