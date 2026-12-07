package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"fluxo/internal/services/laravelgoruntime"
	"fluxo/internal/services/laravelrust"
	sitepkg "fluxo/internal/services/site"
)

// Only supported native options are accepted. Missing fields preserve saved
// settings; the legacy empty object never changes the environment.
type compiledQueueSelection struct {
	Connection string
	fields     map[string]json.RawMessage
}

func compiledQueueSettingsRequest(w http.ResponseWriter, r *http.Request) (compiledQueueSelection, bool) {
	request := compiledQueueSelection{fields: map[string]json.RawMessage{}}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	var fields *map[string]json.RawMessage
	if err := decoder.Decode(&fields); err != nil || fields == nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Send a JSON object with supported queue worker settings", http.StatusBadRequest)
		return request, false
	}
	fail := func() (compiledQueueSelection, bool) {
		http.Error(w, "Choose a supported queue connection and valid native worker settings", http.StatusBadRequest)
		return request, false
	}
	for name, raw := range *fields {
		if string(raw) == "null" {
			return fail()
		}
		switch name {
		case "connection":
			if err := json.Unmarshal(raw, &request.Connection); err != nil || !laravelgoruntime.AsyncQueueConnection(request.Connection) {
				return fail()
			}
		case "queues":
			var value string
			if json.Unmarshal(raw, &value) != nil {
				return fail()
			}
			request.fields[name] = raw
		case "concurrency", "sleep_seconds", "max_jobs", "max_time_seconds":
			var value int
			if json.Unmarshal(raw, &value) != nil {
				return fail()
			}
			request.fields[name] = raw
		default:
			return fail()
		}
	}
	if _, err := request.apply(laravelgoruntime.DefaultQueueSettings()); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return request, false
	}
	return request, true
}

func compiledQueueRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	request, ok := compiledQueueSettingsRequest(w, r)
	if !ok {
		return "", false
	}
	return request.Connection, true
}

func (request compiledQueueSelection) apply(settings laravelgoruntime.QueueSettings) (laravelgoruntime.QueueSettings, error) {
	for name, raw := range request.fields {
		var err error
		switch name {
		case "queues":
			err = json.Unmarshal(raw, &settings.Queues)
		case "concurrency":
			err = json.Unmarshal(raw, &settings.Concurrency)
		case "sleep_seconds":
			err = json.Unmarshal(raw, &settings.SleepSeconds)
		case "max_jobs":
			err = json.Unmarshal(raw, &settings.MaxJobs)
		case "max_time_seconds":
			err = json.Unmarshal(raw, &settings.MaxTimeSeconds)
		}
		if err != nil {
			return settings, err
		}
	}
	return laravelgoruntime.ValidateQueueSettings(settings)
}

func applyCompiledQueueSelection(ctx context.Context, id int, request compiledQueueSelection) error {
	connection := request.Connection
	if connection == "" {
		config, err := laravelgoruntime.Load(id)
		if err != nil {
			return err
		}
		connection, err = config.QueueConnection()
		if err != nil {
			return err
		}
	}
	if !laravelgoruntime.AsyncQueueConnection(connection) {
		return errors.New("choose database, redis or sqs before starting the queue worker")
	}
	if len(request.fields) == 0 {
		return activateCompiledQueueWorker(ctx, id, connection)
	}
	previous, err := laravelgoruntime.LoadQueueSettings(id)
	if err != nil {
		return err
	}
	settings, err := request.apply(previous)
	if err != nil {
		return err
	}
	return activateCompiledQueueWorker(ctx, id, connection, settings)
}

func compiledQueueConfiguration(id int, connection string) (map[string]any, error) {
	settings, err := laravelgoruntime.LoadQueueSettings(id)
	if err != nil {
		return nil, err
	}
	return map[string]any{"connection": connection, "queues": settings.Queues, "concurrency": settings.Concurrency, "sleep_seconds": settings.SleepSeconds, "max_jobs": settings.MaxJobs, "max_time_seconds": settings.MaxTimeSeconds, "processes": 1}, nil
}

type compiledQueueEnvironment interface {
	Close() error
	Verify() error
	Rollback() error
}

var changeCompiledQueueEnvironment = func(config laravelgoruntime.Site, connection string) (compiledQueueEnvironment, error) {
	return sitepkg.ChangeQueueEnvironment(config.Path, config.AppType, connection)
}
var setCompiledRuntimeWorker = laravelgoruntime.SetWorker
var restartCompiledApplication = laravelgoruntime.RestartApplication
var restartCompiledRoles = laravelgoruntime.StartRoles

func activateCompiledQueueWorker(ctx context.Context, siteID int, connection string, configured ...laravelgoruntime.QueueSettings) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	config, err := laravelgoruntime.Load(siteID)
	if err != nil {
		return err
	}
	_, workerKind := config.Kinds()
	workerBefore, err := laravelgoruntime.RoleEnabled(siteID, workerKind)
	if err != nil {
		return err
	}
	if config.AppType == laravelrust.AppType && laravelgoruntime.WorkerSetupState(siteID) != "" {
		return errors.New("complete the existing worker recovery before changing its queue connection")
	}
	previousSettings, err := laravelgoruntime.LoadQueueSettings(siteID)
	if err != nil {
		return err
	}
	desiredSettings := previousSettings
	if len(configured) > 0 {
		desiredSettings, err = laravelgoruntime.ValidateQueueSettings(configured[0])
		if err != nil {
			return err
		}
	}
	settingsSaved := false
	change, err := changeCompiledQueueEnvironment(config, connection)
	if change == nil {
		if err == nil {
			err = errors.New("could not prepare the app environment change")
		}
		return err
	}
	defer change.Close()
	workerAttempted, appAttempted := false, false
	defer func() {
		if err == nil {
			return
		}
		recoverCtx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if workerAttempted && !workerBefore {
			err = errors.Join(err, setCompiledRuntimeWorker(recoverCtx, siteID, false))
		}
		if rollbackErr := change.Rollback(); rollbackErr != nil {
			err = errors.Join(err, rollbackErr)
			return
		}
		if settingsSaved {
			if restoreErr := laravelgoruntime.RestoreQueueSettings(recoverCtx, siteID, desiredSettings, previousSettings); restoreErr != nil {
				err = errors.Join(err, restoreErr)
				return
			}
		}
		if workerBefore && workerAttempted {
			err = errors.Join(err, restartCompiledRoles(recoverCtx, siteID))
		} else if appAttempted {
			err = errors.Join(err, restartCompiledApplication(recoverCtx, siteID))
		}
	}()
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if len(configured) > 0 && desiredSettings != previousSettings {
		if err = laravelgoruntime.SaveQueueSettings(ctx, siteID, desiredSettings); err != nil {
			return err
		}
		settingsSaved = true
	}
	workerAttempted = true
	if err = setCompiledRuntimeWorker(ctx, siteID, true, connection); err != nil {
		return err
	}
	appAttempted = true
	if workerBefore {
		err = restartCompiledRoles(ctx, siteID)
	} else {
		err = restartCompiledApplication(ctx, siteID)
	}
	if err != nil {
		return err
	}
	return change.Verify()
}
