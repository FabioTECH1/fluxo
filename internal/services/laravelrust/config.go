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
	"unicode"
	"unicode/utf8"
)

const (
	AppType          = "laravel-rust"
	AppKind          = "laravel_rust_app"
	QueueKind        = "laravel_rust_queue"
	SchedulerName    = "Laravel Rust Scheduler"
	ReleaseDirectory = ".fluxo-rust"
)

var releaseID = regexp.MustCompile(`^[0-9]{14}-[1-9][0-9]*$`)

func IsRole(kind string) bool { return kind == AppKind || kind == QueueKind }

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
	return ParseEnvValue(data, name)
}

// ParseEnvValue shares the framework's effective-value rules with new-site
// template provisioning, without creating or replacing an environment file.
func ParseEnvValue(data []byte, name string) (string, error) {
	if len(data) > 1<<20 {
		return "", errors.New("Laravel Rust .env exceeds its size limit")
	}
	return dotenvValue(data, name)
}

// EnvValueContinues uses the same value grammar as effective-value inspection.
// Callers locating editable statements must retain every quoted continuation,
// including quoted spans after literal text or a previously closed quote.
func EnvValueContinues(value string) (bool, error) {
	if len(value) > 64<<10 {
		return false, errors.New("Laravel Rust environment value exceeds its size limit")
	}
	_, more, valid := parseDotenvValue(value, nil)
	if more {
		return true, nil
	}
	if !valid {
		return false, errors.New("invalid Laravel Rust environment value")
	}
	return false, nil
}

type dotenvAssignment struct {
	value      string
	unresolved bool
}

var dotenvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)

// These names are supplied by at least one managed build, command, Scheduler
// or service environment. Dotenvy prefers the process value when expanding
// them, so a file-only preview cannot safely infer the resulting app setting.
func managedDotenvVariable(name string) bool {
	switch name {
	case "FLUXO_APPLICATION_SCRIPT", "FLUXO_PHP_VERSION", "FLUXO_PHP", "FLUXO_COMPOSER", "FLUXO_SITE_PATH",
		"FLUXO_ACTIVE_SITE_PATH", "FLUXO_DEPLOY_PATH", "FLUXO_WEB_ROOT", "FLUXO_BRANCH", "FLUXO_REPO",
		"FLUXO_DOMAIN", "FLUXO_APP_TYPE", "FLUXO_APP_PORT", "FLUXO_RELEASE_ID", "FLUXO_MANAGED_LIFECYCLE",
		"FLUXO_TARGET_COMMIT", "FLUXO_RUST_HELPER", "FLUXO_RUST_BIN", "FLUXO_RUST_VERSION", "FLUXO_RUST_TARGET",
		"FLUXO_RUST_DATABASE_FEATURE", "FLUXO_RUST_SSR", "FLUXO_ARTIFACT_PATH", "FLUXO_RUST_PROJECT",
		"FLUXO_RUST_PACKAGE", "FLUXO_RUST_BINARY", "FLUXO_RUST_FRONTEND":
		return true
	case "APP_BASE_PATH", "SERVER_HOST", "SERVER_PORT", "HOME", "USER", "LOGNAME", "PATH", "LANG",
		"PWD", "OLDPWD", "SHLVL", "_", "GIT_SSH_COMMAND", "NO_COLOR", "CARGO_HOME", "CARGO_TARGET_DIR",
		"RUSTC", "RUSTDOC", "RUSTC_WRAPPER", "RUSTC_WORKSPACE_WRAPPER":
		return true
	// systemd supplies these independently of the site's dotenv file. The
	// invocation and journal identifiers apply to the generated app/worker units.
	case "SHELL", "INVOCATION_ID", "SYSTEMD_EXEC_PID", "JOURNAL_STREAM",
		"MEMORY_PRESSURE_WATCH", "MEMORY_PRESSURE_WRITE":
		return true
	}
	return false
}

// Match the pinned framework's dotenv assignments and first-value lookup.
// Managed release inputs may expand earlier file assignments. The panel does
// not borrow its own process environment to guess the service's inputs.
func dotenvValue(data []byte, name string) (string, error) {
	if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
		return "", errors.New("invalid Laravel Rust .env encoding")
	}
	earlier := make(map[string]dotenvAssignment)
	var wanted dotenvAssignment
	found := false
	total := 0
	lines := strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		number := i + 1
		key, raw, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if prefix, rest := dotenvWord(key); prefix == "export" && rest != "" {
			key = rest
		}
		if !ok || !dotenvKey.MatchString(key) {
			return "", fmt.Errorf("invalid Laravel Rust .env assignment on line %d", number)
		}
		raw = strings.TrimLeftFunc(raw, unicode.IsSpace)
		var assignment dotenvAssignment
		for {
			var more bool
			assignment, more, ok = parseDotenvValue(raw, earlier)
			if !more || i+1 == len(lines) {
				break
			}
			i++
			// The file is size bounded, but avoid repeatedly parsing a large
			// multiline value one line at a time.
			if i-number >= 64 || len(raw)+len(lines[i]) > 64<<10 {
				return "", fmt.Errorf("Laravel Rust .env assignment on line %d is too large", number)
			}
			raw += "\n" + lines[i]
		}
		if !ok {
			return "", fmt.Errorf("invalid Laravel Rust .env value on line %d", number)
		}
		total += len(assignment.value)
		if total > 4<<20 {
			return "", errors.New("expanded Laravel Rust .env exceeds its size limit")
		}
		if key == name && !found {
			wanted, found = assignment, true
		}
		earlier[key] = assignment
	}
	if wanted.unresolved {
		return "", fmt.Errorf("%s must use literal values or .env variables that are not set by the managed runtime", name)
	}
	value := wanted.value
	if len(value) >= 2 && (value[0] == '\'' || value[0] == '"') && value[0] == value[len(value)-1] {
		value = value[1 : len(value)-1]
	}
	switch strings.ToLower(value) {
	case "null", "(null)", "empty", "(empty)":
		return "", nil
	}
	return value, nil
}

func dotenvWord(s string) (string, string) {
	if end := strings.IndexFunc(s, unicode.IsSpace); end >= 0 {
		return s[:end], strings.TrimSpace(s[end:])
	}
	return s, ""
}

func parseDotenvValue(input string, earlier map[string]dotenvAssignment) (dotenvAssignment, bool, bool) {
	input = strings.TrimRightFunc(input, unicode.IsSpace)
	if strings.HasPrefix(input, "#") {
		return dotenvAssignment{}, false, true
	}
	var out strings.Builder
	unresolved := false
	var quote rune
	for len(input) != 0 {
		r, size := utf8.DecodeRuneInString(input)
		input = input[size:]
		switch {
		case r == quote:
			quote = 0
		case quote == '\'':
			out.WriteRune(r)
		case r == '\\':
			if input == "" {
				return dotenvAssignment{}, true, false
			}
			escaped, size := utf8.DecodeRuneInString(input)
			input = input[size:]
			switch escaped {
			case '\\', '\'', '"', '$', ' ':
				out.WriteRune(escaped)
			case 'n':
				out.WriteByte('\n')
			default:
				return dotenvAssignment{}, false, false
			}
		case r == '$':
			var key string
			var delimiter rune
			if rest, braced := strings.CutPrefix(input, "{"); braced {
				var closed bool
				key, input, closed = strings.Cut(rest, "}")
				if !closed {
					return dotenvAssignment{}, false, false
				}
			} else {
				end := strings.IndexFunc(input, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
				if end < 0 {
					end = len(input)
				}
				key, input = input[:end], input[end:]
				// dotenvy emits the delimiter after an unbraced expansion.
				// Refuse quote/escape delimiters instead of guessing a value.
				if strings.HasPrefix(input, "\"") || strings.HasPrefix(input, "'") || strings.HasPrefix(input, "\\") {
					return dotenvAssignment{}, false, false
				}
				if input != "" && !strings.HasPrefix(input, "$") {
					delimiter, size = utf8.DecodeRuneInString(input)
					input = input[size:]
				}
			}
			assignment, found := earlier[key]
			unresolved = unresolved || key != "" && (managedDotenvVariable(key) || !found || assignment.unresolved)
			out.WriteString(assignment.value)
			if delimiter != 0 {
				out.WriteRune(delimiter)
			}
		case quote == '"':
			out.WriteRune(r)
		case r == '"' || r == '\'':
			quote = r
		case r == ' ' || r == '\t':
			remainder := strings.TrimLeft(input, " \t")
			return dotenvAssignment{out.String(), unresolved}, false, remainder == "" || strings.HasPrefix(remainder, "#")
		default:
			out.WriteRune(r)
		}
		if out.Len() > 64<<10 {
			return dotenvAssignment{}, false, false
		}
	}
	return dotenvAssignment{out.String(), unresolved}, quote != 0, quote == 0
}
