package laravelgo

import (
	"os"
	"strings"
)

// QueueConnection reads the Go site's own regular .env file with the same
// nonblocking, no-follow and size bounds as the project manifests. It does not
// execute or expand environment contents.
func QueueConnection(sitePath string) (string, error) {
	root, err := os.OpenRoot(sitePath)
	if err != nil {
		return "", err
	}
	defer root.Close()
	data, err := readProjectFile(root, ".env")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, value, found := strings.Cut(strings.TrimSpace(strings.TrimPrefix(line, "export ")), "=")
		if !found || strings.TrimSpace(name) != "QUEUE_CONNECTION" {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		return strings.TrimSpace(value), nil
	}
	return "", nil
}
