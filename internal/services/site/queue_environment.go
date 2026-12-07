package site

import (
	"errors"
	"os"
	"syscall"

	"fluxo/internal/services/laravelrust"
	"github.com/google/uuid"
	"github.com/joho/godotenv"
)

var ErrQueueEnvironmentChanged = errors.New("the app environment changed during queue setup; its newer contents were preserved")

type QueueEnvironmentChange struct {
	root          *os.Root
	before, after string
}

// ChangeQueueEnvironment always reads the current file, never a browser copy.
// Only QUEUE_CONNECTION is merged; unrelated statements retain their bytes.
func ChangeQueueEnvironment(path, appType, connection string) (*QueueEnvironmentChange, error) {
	root, err := openRustEnvironmentRoot(path)
	if err != nil {
		return nil, err
	}
	change, err := changeQueueEnvironmentAt(root, appType, connection)
	if change == nil {
		root.Close()
	}
	return change, err
}

func preserveQueueEnvironmentSettings(before, after, appType string) error {
	keys := []string{"APP_KEY", "APP_PREVIOUS_KEYS", "DATABASE_URL", "DB_CONNECTION", "DB_WRITE_URL", "DB_READ_HOSTS"}
	if appType == "laravel-rust" {
		for _, key := range keys {
			old, oldErr := laravelrust.ParseEnvValue([]byte(before), key)
			updated, err := laravelrust.ParseEnvValue([]byte(after), key)
			if oldErr != nil || err != nil {
				return errors.New("could not safely read the app environment")
			}
			if old != updated {
				return errors.New("QUEUE_CONNECTION also changes " + key + "; separate those settings in Environment first")
			}
		}
		return nil
	}
	old, oldErr := godotenv.Unmarshal(before)
	updated, err := godotenv.Unmarshal(after)
	if oldErr != nil || err != nil {
		return errors.New("could not safely read the app environment")
	}
	for _, key := range keys {
		if old[key] != updated[key] {
			return errors.New("QUEUE_CONNECTION also changes " + key + "; separate those settings in Environment first")
		}
	}
	return nil
}

func changeQueueEnvironmentAt(root *os.Root, appType, connection string) (*QueueEnvironmentChange, error) {
	if (appType != "laravel-go" && appType != "laravel-rust") || (connection != "database" && connection != "redis" && connection != "sqs") {
		return nil, errors.New("choose database, redis or sqs for the compiled Laravel queue")
	}
	before, err := readRustEnvironment(root)
	if err != nil {
		return nil, err
	}
	var after string
	if appType == "laravel-rust" {
		after, err = mergeRustDotEnvValues(before, map[string]string{"QUEUE_CONNECTION": connection})
	} else {
		after = mergeDotEnvValues(before, map[string]string{"QUEUE_CONNECTION": connection})
	}
	if err != nil {
		return nil, err
	}
	if err := preserveQueueEnvironmentSettings(before, after, appType); err != nil {
		return nil, err
	}
	change := &QueueEnvironmentChange{root: root, before: before, after: after}
	if after != before {
		err = writeQueueEnvironment(root, after, before)
	}
	return change, err
}

func (c *QueueEnvironmentChange) Close() error { return c.root.Close() }

func (c *QueueEnvironmentChange) Verify() error {
	current, err := readRustEnvironment(c.root)
	if err != nil {
		return err
	}
	if current != c.after {
		return ErrQueueEnvironmentChanged
	}
	return nil
}

func (c *QueueEnvironmentChange) Rollback() error {
	if c.before == c.after {
		return nil
	}
	current, err := readRustEnvironment(c.root)
	if err != nil {
		return err
	}
	if current == c.before {
		return syncQueueEnvironment(c.root)
	}
	if current != c.after {
		return ErrQueueEnvironmentChanged
	}
	return writeQueueEnvironment(c.root, c.before, c.after)
}

func writeQueueEnvironment(root *os.Root, content, expected string) error {
	if len(content) > MaxRustEnvironment {
		return errors.New("queue environment exceeds 1 MiB")
	}
	before, err := root.Lstat(".env")
	if err != nil || !before.Mode().IsRegular() {
		return errors.New("queue setup requires a regular app environment")
	}
	owner, ok := before.Sys().(*syscall.Stat_t)
	if !ok {
		return errors.New("could not identify the app environment owner")
	}
	name := ".env.queue-" + uuid.NewString()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(name)
	_, err = file.WriteString(content)
	if err == nil {
		err = file.Chown(int(owner.Uid), int(owner.Gid))
	}
	if err == nil {
		err = file.Chmod(before.Mode().Perm())
	}
	if err = errors.Join(err, file.Sync(), file.Close()); err != nil {
		return err
	}
	current, err := readRustEnvironment(root)
	if err != nil {
		return err
	}
	named, err := root.Lstat(".env")
	if err != nil || !os.SameFile(before, named) || current != expected {
		return ErrQueueEnvironmentChanged
	}
	if err := root.Rename(name, ".env"); err != nil {
		return err
	}
	return syncQueueEnvironment(root)
}

func syncQueueEnvironment(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
