package site

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	gitservice "fluxo/internal/services/git"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/mysql"
	"fluxo/internal/services/nginx"
	"fluxo/internal/syscmd"
)

type LaravelGoApp struct{}

func (*LaravelGoApp) DefaultWebRoot() string { return "/public" }
func (*LaravelGoApp) DefaultDeployScript(_, _, _ string) string {
	return laravelgo.ApplicationBuildCommands
}

func (*LaravelGoApp) DefaultEnv(req ProvisionRequest) string {
	databaseURL := ""
	session, cache, queue := "cookie", "memory", "sync"
	if req.DatabaseName != "" {
		port := "5432"
		if req.DatabaseEngine == "mysql" || req.DatabaseEngine == "mariadb" {
			port = "3306"
		}
		u := url.URL{Scheme: req.DatabaseEngine, Host: "127.0.0.1:" + port, Path: "/" + req.DatabaseName,
			User: url.UserPassword(req.DatabaseUser, req.DatabasePassword)}
		databaseURL = strings.ReplaceAll(u.String(), "'", "%27")
		session, cache, queue = "database", "database", "database"
	}
	return fmt.Sprintf("APP_NAME=Fluxo\nAPP_ENV=production\nAPP_DEBUG=false\nAPP_KEY=\nAPP_URL=http://%s\nDATABASE_URL='%s'\nSERVER_HOST=127.0.0.1\nSERVER_PORT=%d\nLOG_CHANNEL=stderr\nINERTIA_SSR=false\nSESSION_DRIVER=%s\nCACHE_STORE=%s\nQUEUE_CONNECTION=%s\n", req.Domain, databaseURL, req.AppPort, session, cache, queue)
}

func (*LaravelGoApp) LogSources(domain, sitePath, _ string) []LogSource {
	return []LogSource{
		{ID: "site-nginx-error", Label: "Nginx Error (" + domain + ")", Path: "/var/log/nginx/" + domain + ".error.log"},
		{ID: "site-nginx-access", Label: "Nginx Access (" + domain + ")", Path: "/var/log/nginx/" + domain + ".access.log"},
	}
}

func (app *LaravelGoApp) Provision(ctx context.Context, req ProvisionRequest) error {
	if !laravelgo.Enabled() {
		return fmt.Errorf("Laravel Go is disabled. Check Runtime > Go.")
	}
	if req.DeploymentStrategy != "standard" || req.Repository == "" {
		return fmt.Errorf("Laravel Go requires standard deployment and a source repository")
	}
	if req.DatabaseName != "" {
		switch req.DatabaseEngine {
		case "postgres":
		case "mysql":
			// The panel groups MySQL and MariaDB together. Laravel Go needs the
			// actual dialect in its URL for schema and query generation.
			scheme, err := mysql.DatabaseURLScheme(ctx)
			if err != nil {
				return err
			}
			req.DatabaseEngine = scheme
		default:
			return fmt.Errorf("select MySQL or PostgreSQL, or leave the database disconnected")
		}
	}
	sitePath := filepath.Join("/home/fluxo", req.Domain)
	if err := os.Mkdir(sitePath, 0755); err != nil {
		return err
	}
	if err := ensureSiteOwnedByFluxo(ctx, sitePath); err != nil {
		return err
	}
	repository := "git@github.com:" + req.Repository + ".git"
	out, err := syscmd.RunEnvAsUser(ctx, 2*time.Minute, "fluxo",
		[]string{"HOME=/home/fluxo", "GIT_SSH_COMMAND=" + gitservice.DeploySSHCommand(req.SSHKeyPath)},
		"git", "clone", "--branch", req.Branch, repository, sitePath)
	if err != nil {
		return fmt.Errorf("clone Laravel Go repository: %s: %w", out, err)
	}
	root, err := os.OpenRoot(sitePath)
	if err != nil {
		return err
	}
	defer root.Close()
	if _, err := root.Lstat(".fluxo-go"); !os.IsNotExist(err) {
		return fmt.Errorf("the source repository must not contain .fluxo-go")
	}
	if info, err := root.Lstat("storage"); err == nil && !info.IsDir() {
		return fmt.Errorf("Laravel Go storage must be a directory")
	} else if err != nil && !os.IsNotExist(err) {
		return err
	}
	if _, err := root.Lstat(".env"); !os.IsNotExist(err) {
		return fmt.Errorf("refusing to replace an existing Laravel Go environment file")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	content := strings.Replace(app.DefaultEnv(req), "APP_KEY=\n", "APP_KEY=base64:"+base64.StdEncoding.EncodeToString(key)+"\n", 1)
	file, err := root.OpenFile(".env", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0640)
	if err != nil {
		return err
	}
	credential, err := syscmd.ResolveCredential("fluxo")
	if err != nil {
		file.Close()
		return err
	}
	if err := file.Chown(int(credential.Uid), int(credential.Gid)); err != nil {
		file.Close()
		return err
	}
	_, writeErr := file.WriteString(content)
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	if _, err := syscmd.RunAsUserInDir(ctx, 10*time.Second, "fluxo", sitePath, "mkdir", "-p", "-m", "0750", "--", "storage"); err != nil {
		return err
	}
	return nginx.GenerateConfig(req.Domain, filepath.Join(sitePath, "public"), "", laravelgo.AppType, req.AppPort, "", "")
}
