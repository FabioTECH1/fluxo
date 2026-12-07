package laravelgo

import (
	"os"

	"github.com/joho/godotenv"
)

// QueueConnection reads the Go site's own regular .env file with the same
// nonblocking, no-follow and size bounds as the project manifests. The pinned
// framework parser supplies duplicate and file-variable expansion semantics.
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
	environment, err := godotenv.Unmarshal(string(data))
	if err != nil {
		return "", err
	}
	return environment["QUEUE_CONNECTION"], nil
}
