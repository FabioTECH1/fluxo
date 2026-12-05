package php

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"fluxo/internal/syscmd"
)

var detailBranchPattern = regexp.MustCompile(`^[0-9]{1,2}\.[0-9]{1,2}$`)
var extensionNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$`)

// InstalledExtensions reports extension definitions shipped by installed branch
// packages. It never loads PHP, reads php.ini, or executes extension startup code.
// Built-in modules and manually installed extensions are outside this inventory.
func InstalledExtensions(ctx context.Context, branch string) ([]string, error) {
	if !detailBranchPattern.MatchString(branch) {
		return nil, fmt.Errorf("invalid PHP branch")
	}
	output, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/dpkg-query", "-W", "-f=${Package}\t${db:Status-Status}\n", "php"+branch+"-*")
	if err != nil {
		return nil, fmt.Errorf("could not read PHP extension packages: %w", err)
	}
	packages := installedBranchPackages(output, branch)
	if len(packages) == 0 {
		return []string{}, nil
	}
	args := append([]string{"-L"}, packages...)
	files, err := syscmd.Run(ctx, 5*time.Second, "/usr/bin/dpkg-query", args...)
	if err != nil {
		return nil, fmt.Errorf("could not read PHP extension files: %w", err)
	}
	return extensionNames(files, branch), nil
}

func installedBranchPackages(output, branch string) []string {
	prefix := "php" + branch + "-"
	seen := map[string]bool{}
	result := []string{}
	for _, line := range strings.Split(output, "\n") {
		fields := strings.Split(line, "\t")
		if len(fields) != 2 || fields[1] != "installed" || !strings.HasPrefix(fields[0], prefix) || !extensionNamePattern.MatchString(strings.TrimPrefix(fields[0], prefix)) || seen[fields[0]] {
			continue
		}
		seen[fields[0]] = true
		result = append(result, fields[0])
	}
	return result
}

func extensionNames(files, branch string) []string {
	seen := map[string]bool{}
	result := []string{}
	for _, file := range strings.Split(files, "\n") {
		if !strings.HasPrefix(file, "/usr/share/php"+branch+"-") || path.Clean(file) != file || !strings.HasSuffix(file, ".ini") {
			continue
		}
		name := strings.TrimSuffix(path.Base(file), ".ini")
		if !extensionNamePattern.MatchString(name) || seen[name] {
			continue
		}
		seen[name] = true
		result = append(result, name)
	}
	sort.Strings(result)
	return result
}
