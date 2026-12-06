package site

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"fluxo/internal/services/laravelrust"
)

type LaravelRustApp struct{}

func (*LaravelRustApp) DefaultWebRoot() string { return "/public" }
func (*LaravelRustApp) DefaultDeployScript(_, _, _ string) string {
	return laravelrust.ApplicationBuildCommands
}

func (*LaravelRustApp) DefaultEnv(req ProvisionRequest) string {
	var databaseURL, connection string
	session, cache, queue := "cookie", "memory", "sync"
	if req.DatabaseName != "" {
		scheme, port := "postgres", "5432"
		if req.DatabaseEngine == "mysql" || req.DatabaseEngine == "mariadb" {
			scheme, port = "mysql", "3306"
		}
		u := url.URL{Scheme: scheme, Host: "127.0.0.1:" + port, Path: "/" + req.DatabaseName,
			User: url.UserPassword(req.DatabaseUser, req.DatabasePassword)}
		databaseURL = strings.ReplaceAll(u.String(), "'", "%27")
		connection = scheme
		session, cache, queue = "database", "database", "database"
	}
	return fmt.Sprintf("APP_NAME=Fluxo\nAPP_ENV=production\nAPP_DEBUG=false\nAPP_KEY=\nAPP_URL=http://%s\nDATABASE_URL='%s'\nDB_CONNECTION=%s\nSERVER_HOST=127.0.0.1\nSERVER_PORT=%d\nLOG_CHANNEL=stderr\nSESSION_DRIVER=%s\nCACHE_STORE=%s\nQUEUE_CONNECTION=%s\n", req.Domain, databaseURL, connection, req.AppPort, session, cache, queue)
}

func (app *LaravelRustApp) initialEnvironment(root *os.Root, req ProvisionRequest) (string, error) {
	return initialCompiledEnvironmentWithLookup(root, app.DefaultEnv(req), map[string]string{
		"DB_READ_HOSTS": "", "DB_WRITE_URL": "",
	}, func(content, name string) (bool, error) {
		value, err := laravelrust.ParseEnvValue([]byte(content), name)
		return value != "", err
	})
}

func (*LaravelRustApp) LogSources(domain, sitePath, php string) []LogSource {
	return (&LaravelGoApp{}).LogSources(domain, sitePath, php)
}

func (app *LaravelRustApp) Provision(ctx context.Context, req ProvisionRequest) error {
	if req.DeploymentStrategy != "standard" || req.Repository == "" {
		return fmt.Errorf("Laravel Rust requires managed standard deployment and a source repository")
	}
	if req.DatabaseName != "" && req.DatabaseEngine != "postgres" && req.DatabaseEngine != "mysql" && req.DatabaseEngine != "mariadb" {
		return fmt.Errorf("select MySQL or PostgreSQL, or leave the database disconnected")
	}
	return provisionCompiledLaravel(ctx, req, laravelrust.AppType, "Laravel Rust", laravelrust.ReleaseDirectory, app.initialEnvironment)
}
