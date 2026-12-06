// Package laravelrust manages the compiled Laravel Rust application runtime.
package laravelrust

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

const (
	AppType          = "laravel-rust"
	AppKind          = "laravel_rust_app"
	QueueKind        = "laravel_rust_queue"
	SchedulerName    = "Laravel Rust Scheduler"
	ReleaseDirectory = ".fluxo-rust"
)

var releaseID = regexp.MustCompile(`^[0-9]{14}-[1-9][0-9]*$`)

func RuntimePath(path string) string { return filepath.Join(path, ReleaseDirectory, "current") }

func ActiveRelease(path string) (string, error) {
	current := RuntimePath(path)
	target, err := os.Readlink(current)
	if err != nil {
		return "", err
	}
	id, ok := strings.CutPrefix(target, "releases/")
	if !ok {
		return "", errors.New("invalid Laravel Rust release pointer")
	}
	return CandidateRelease(path, id)
}

func CandidateRelease(path, id string) (string, error) {
	if !releaseID.MatchString(id) {
		return "", errors.New("invalid Laravel Rust release ID")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	rel := filepath.Join(ReleaseDirectory, "releases", id)
	for _, dir := range []string{ReleaseDirectory, filepath.Join(ReleaseDirectory, "releases"), rel} {
		info, err := root.Lstat(dir)
		if err != nil || !info.IsDir() {
			return "", errors.New("invalid Laravel Rust release directory")
		}
	}
	return filepath.Join(path, rel), nil
}

func Command(path string, port int, worker bool) string {
	path = RuntimePath(path)
	command := fmt.Sprintf("/usr/bin/env APP_BASE_PATH=%s SERVER_HOST=127.0.0.1 SERVER_PORT=%d %s", path, port, filepath.Join(path, "app"))
	if worker {
		return command + " queue:work --concurrency=1"
	}
	return command + " serve"
}

func SchedulerCommand(path string) string {
	path = filepath.Join(path, ReleaseDirectory, "scheduler-current")
	return fmt.Sprintf("cd %s && exec /usr/bin/env APP_BASE_PATH=%s ./app schedule:run", path, path)
}

func readRegular(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s must be a bounded regular file", name)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, fmt.Errorf("could not read %s within its size limit", name)
	}
	return data, nil
}

func EnvValue(path, name string) (string, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := readRegular(root, ".env", 1<<20)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "export ")), "=")
		if !found || strings.TrimSpace(key) != name {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) > 1 && (value[0] == '\'' || value[0] == '"') {
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				return value[1 : end+1], nil
			}
		}
		value, _, _ = strings.Cut(value, " #")
		return strings.TrimSpace(value), nil
	}
	return "", nil
}
