package laravelgoruntime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"fluxo/internal/database"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/laravelrust"
)

type QueueSettings struct {
	Queues         string `json:"queues"`
	Concurrency    int    `json:"concurrency"`
	SleepSeconds   int    `json:"sleep_seconds"`
	MaxJobs        int    `json:"max_jobs"`
	MaxTimeSeconds int    `json:"max_time_seconds"`
}

func DefaultQueueSettings() QueueSettings { return QueueSettings{Concurrency: 1, SleepSeconds: 3} }

var queueName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,63}$`)

func ValidateQueueSettings(settings QueueSettings) (QueueSettings, error) {
	if settings.Concurrency < 1 || settings.Concurrency > 64 || settings.SleepSeconds < 0 || settings.SleepSeconds > 60 || settings.MaxJobs < 0 || settings.MaxJobs > 1000000 || settings.MaxTimeSeconds < 0 || settings.MaxTimeSeconds > 86400 {
		return settings, errors.New("choose 1–64 concurrent jobs, sleep 0–60 seconds, up to 1000000 jobs and a runtime of 0–86400 seconds")
	}
	if len(settings.Queues) > 512 {
		return settings, errors.New("queue names are too long")
	}
	if strings.TrimSpace(settings.Queues) == "" {
		settings.Queues = ""
		return settings, nil
	}
	names := strings.Split(settings.Queues, ",")
	if len(names) > 16 {
		return settings, errors.New("choose up to 16 queue names in priority order")
	}
	seen := map[string]bool{}
	for i, name := range names {
		name = strings.TrimSpace(name)
		if !queueName.MatchString(name) || seen[name] {
			return settings, errors.New("use distinct queue names containing letters, numbers, dots, colons, underscores or hyphens")
		}
		seen[name] = true
		names[i] = name
	}
	settings.Queues = strings.Join(names, ",")
	return settings, nil
}

func LoadQueueSettings(siteID int) (QueueSettings, error) {
	settings := DefaultQueueSettings()
	err := database.DB.QueryRow("SELECT queues,concurrency,sleep_seconds,max_jobs,max_time_seconds FROM native_queue_workers WHERE site_id=?", siteID).Scan(&settings.Queues, &settings.Concurrency, &settings.SleepSeconds, &settings.MaxJobs, &settings.MaxTimeSeconds)
	if errors.Is(err, sql.ErrNoRows) {
		return settings, nil
	}
	if err != nil {
		return settings, err
	}
	checked, err := ValidateQueueSettings(settings)
	if err != nil || checked != settings {
		return settings, errors.New("saved queue worker settings need review")
	}
	return settings, nil
}

func SaveQueueSettings(ctx context.Context, siteID int, settings QueueSettings) error {
	settings, err := ValidateQueueSettings(settings)
	if err != nil {
		return err
	}
	_, err = database.DB.ExecContext(ctx, `INSERT INTO native_queue_workers(site_id,queues,concurrency,sleep_seconds,max_jobs,max_time_seconds) VALUES(?,?,?,?,?,?) ON CONFLICT(site_id) DO UPDATE SET queues=excluded.queues,concurrency=excluded.concurrency,sleep_seconds=excluded.sleep_seconds,max_jobs=excluded.max_jobs,max_time_seconds=excluded.max_time_seconds`, siteID, settings.Queues, settings.Concurrency, settings.SleepSeconds, settings.MaxJobs, settings.MaxTimeSeconds)
	return err
}

func WorkerCommand(config Site, connection string, settings QueueSettings) (string, error) {
	settings, err := ValidateQueueSettings(settings)
	if err != nil {
		return "", err
	}
	var base string
	switch config.AppType {
	case laravelgo.AppType:
		if !AsyncQueueConnection(connection) {
			return "", errors.New("choose database, redis or sqs for the queue connection")
		}
		base = laravelgo.Command(config.Path, config.Port, false)
	case laravelrust.AppType:
		base = strings.TrimSuffix(laravelrust.Command(config.Path, config.Port, true), " queue:work --concurrency=1")
	default:
		return "", errors.New("queue settings require a Go or Rust application")
	}
	command := base + " queue:work --concurrency=" + strconv.Itoa(settings.Concurrency)
	if settings.Queues != "" {
		command += " --queue=" + settings.Queues
	}
	if settings.SleepSeconds != 3 {
		command += " --sleep=" + strconv.Itoa(settings.SleepSeconds)
	}
	if settings.MaxJobs != 0 {
		command += " --max-jobs=" + strconv.Itoa(settings.MaxJobs)
	}
	if settings.MaxTimeSeconds != 0 {
		command += " --max-time=" + strconv.Itoa(settings.MaxTimeSeconds)
	}
	if config.AppType == laravelgo.AppType {
		command += " " + connection
	}
	return command, nil
}

// ParseWorkerCommand accepts only the exact canonical command generated for
// this site and supported native options. A changed arbitrary row cannot grant
// ownership of another executable, path or command.
func ParseWorkerCommand(config Site, command string) (QueueSettings, string, error) {
	settings := DefaultQueueSettings()
	connection := ""
	base := laravelgo.Command(config.Path, config.Port, false)
	if config.AppType == laravelrust.AppType {
		base = strings.TrimSuffix(laravelrust.Command(config.Path, config.Port, true), " queue:work --concurrency=1")
	}
	rest, ok := strings.CutPrefix(command, base+" queue:work ")
	if !ok {
		return settings, connection, errors.New("worker command no longer matches its site")
	}
	flags := strings.Fields(rest)
	if config.AppType == laravelgo.AppType {
		if len(flags) == 0 {
			return settings, connection, errors.New("worker connection is missing")
		}
		connection = flags[len(flags)-1]
		flags = flags[:len(flags)-1]
	}
	seen := map[string]bool{}
	for _, flag := range flags {
		key, value, ok := strings.Cut(flag, "=")
		if !ok || seen[key] {
			return settings, connection, errors.New("worker flags need review")
		}
		seen[key] = true
		if key == "--queue" {
			settings.Queues = value
			continue
		}
		number, err := strconv.Atoi(value)
		if err != nil {
			return settings, connection, errors.New("worker flags need review")
		}
		switch key {
		case "--concurrency":
			settings.Concurrency = number
		case "--sleep":
			settings.SleepSeconds = number
		case "--max-jobs":
			settings.MaxJobs = number
		case "--max-time":
			settings.MaxTimeSeconds = number
		default:
			return settings, connection, fmt.Errorf("unsupported native worker flag %s", key)
		}
	}
	expected, err := WorkerCommand(config, connection, settings)
	if err != nil || command != expected {
		return settings, connection, errors.New("worker command is not its canonical saved configuration")
	}
	return settings, connection, nil
}

func RestoreQueueSettings(ctx context.Context, siteID int, expected, previous QueueSettings) error {
	previous, err := ValidateQueueSettings(previous)
	if err != nil {
		return err
	}
	result, err := database.DB.ExecContext(ctx, `UPDATE native_queue_workers SET queues=?,concurrency=?,sleep_seconds=?,max_jobs=?,max_time_seconds=? WHERE site_id=? AND queues=? AND concurrency=? AND sleep_seconds=? AND max_jobs=? AND max_time_seconds=?`, previous.Queues, previous.Concurrency, previous.SleepSeconds, previous.MaxJobs, previous.MaxTimeSeconds, siteID, expected.Queues, expected.Concurrency, expected.SleepSeconds, expected.MaxJobs, expected.MaxTimeSeconds)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil || changed != 1 {
		return errors.Join(errors.New("queue settings changed during setup; newer settings were preserved"), err)
	}
	return nil
}
