package site

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"fluxo/internal/safeinput"
	"fluxo/internal/syscmd"
	"github.com/google/uuid"
)

const MaxRustEnvironment = 1 << 20

func readRustEnvironment(root *os.Root) (string, error) {
	file, err := root.OpenFile(".env", os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxRustEnvironment {
		return "", errors.New("Laravel Rust requires a regular .env no larger than 1 MiB")
	}
	content, err := io.ReadAll(io.LimitReader(file, MaxRustEnvironment+1))
	if err != nil || len(content) > MaxRustEnvironment {
		return "", errors.New("could not read Laravel Rust environment within its size limit")
	}
	return string(content), nil
}

func openRustEnvironmentRoot(path string) (*os.Root, error) {
	path, err := safeinput.NormalizeManagedSitePath(path)
	if err != nil {
		return nil, err
	}
	parent, err := os.OpenRoot(safeinput.ManagedSitesRoot)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return parent.OpenRoot(path[len(safeinput.ManagedSitesRoot)+1:])
}

func ReadRustEnvironment(path string) (string, error) {
	root, err := openRustEnvironmentRoot(path)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return readRustEnvironment(root)
}

func SaveRustEnvironment(path, content string) error {
	root, err := openRustEnvironmentRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := readRustEnvironment(root); err != nil && !os.IsNotExist(err) {
		return err
	}
	return writeRustEnvironment(root, content)
}

// UpdateRustAppURL merges only the managed canonical URL on an explicit
// certificate change. Deployment and compiler operations never write the .env.
func UpdateRustAppURL(path, domain string, ssl bool) error {
	if !safeinput.ValidateDomain(domain) {
		return fmt.Errorf("invalid Laravel Rust site domain")
	}
	root, err := openRustEnvironmentRoot(path)
	if err != nil {
		return err
	}
	defer root.Close()
	before, err := readRustEnvironment(root)
	if err != nil {
		return err
	}
	scheme := "http://"
	if ssl {
		scheme = "https://"
	}
	after := mergeDotEnvValues(before, map[string]string{"APP_URL": scheme + domain})
	if after == before {
		return nil
	}
	return writeRustEnvironment(root, after)
}

func writeRustEnvironment(root *os.Root, content string) error {
	if len(content) > MaxRustEnvironment {
		return errors.New("Laravel Rust environment exceeds 1 MiB")
	}
	credential, err := syscmd.ResolveCredential("fluxo")
	if err != nil {
		return err
	}
	if credential.Uid == 0 {
		return errors.New("invalid Laravel Rust environment owner")
	}
	name := ".env.tmp-" + uuid.NewString()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0640)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, err = file.WriteString(content)
	if err == nil {
		err = file.Chown(int(credential.Uid), int(credential.Gid))
	}
	if err := errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	return root.Rename(name, ".env")
}
