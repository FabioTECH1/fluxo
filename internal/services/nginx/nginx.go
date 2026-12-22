// Package nginx manages Nginx virtual host configs, symlinks, syntax checks, and reloads.
package nginx

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	sslservice "fluxo/internal/services/ssl"
	"fluxo/internal/syscmd"
)

const (
	sitesAvailable     = "/etc/nginx/sites-available"
	sitesEnabled       = "/etc/nginx/sites-enabled"
	defaultSite        = "-fluxo-default"
	defaultEnabledSite = "zzzzzzzzzzzz-fluxo-default"
	managedHeader      = "# Managed by Fluxo."
)

var (
	defaultServerMu     sync.Mutex
	defaultServerLoaded bool
	defaultServerError  string
	nginxBinaryPath     = "/usr/sbin/nginx"
)

type defaultServerEnvironment struct {
	sitesAvailable string
	sitesEnabled   string
	ensureCert     func() (string, string, error)
	validate       func(context.Context) error
	reload         func(context.Context) error
	reloadRequired bool
	start          func(context.Context) error
}

type siteConfigEnvironment struct {
	sitesAvailable string
	sitesEnabled   string
	validate       func(context.Context) error
	reload         func(context.Context) error
}

type nginxConfigChange struct {
	path     string
	previous []byte
	mode     os.FileMode
}

// HostCertificate describes the certificate served for one hostname. Empty
// certificate paths keep that hostname on HTTP until SSL is configured.
type HostCertificate struct {
	RejectTLS  bool
	Domain     string
	CertPath   string
	KeyPath    string
	RedirectTo string
}

type hostGroup struct {
	rejectTLS  bool
	certPath   string
	keyPath    string
	domains    []string
	redirectTo string
}

// EnsureDirs creates Nginx config directories if they don't exist.
func EnsureDirs() error {
	return ensureDirs(sitesAvailable, sitesEnabled)
}

func ensureDirs(available, enabled string) error {
	if err := os.MkdirAll(available, 0755); err != nil {
		return fmt.Errorf("failed to create Nginx sites-available directory: %w", err)
	}
	if err := os.MkdirAll(enabled, 0755); err != nil {
		return fmt.Errorf("failed to create Nginx sites-enabled directory: %w", err)
	}
	return nil
}

// EnsureDefaultServer installs an explicit catch-all for every Fluxo-managed site.
// Nginx otherwise serves the first virtual host when no server_name matches.
func EnsureDefaultServer(ctx context.Context) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	return ensureDefaultServerProduction(ctx)
}

func ensureDefaultServerProduction(ctx context.Context) error {
	return applyDefaultServer(ctx, nil)
}

func applyDefaultServer(ctx context.Context, start func(context.Context) error) error {
	if err := TrafficRecoveryReady(); err != nil {
		return err
	}
	if _, err := os.Stat(nginxBinaryPath); err != nil {
		if os.IsNotExist(err) {
			err = fmt.Errorf("nginx is not installed")
		} else {
			err = fmt.Errorf("failed to inspect Nginx installation: %w", err)
		}
		defaultServerMu.Lock()
		defaultServerLoaded = false
		defaultServerError = err.Error()
		defaultServerMu.Unlock()
		return err
	}

	defaultServerMu.Lock()
	defer defaultServerMu.Unlock()

	err := ensureHTTPDefaults(ctx, httpDefaultsEnvironment{
		path: httpDefaultsPath, trusted: trustedHTTPDefaultsPath,
		validate: validateConfig, loaded: loadedHTTPDefaults,
	})
	if err == nil {
		err = ensureDefaultServer(ctx, defaultServerEnvironment{
			sitesAvailable: sitesAvailable,
			sitesEnabled:   sitesEnabled,
			ensureCert:     sslservice.EnsureNginxFallbackCertificate,
			validate:       validateConfig,
			reload:         reloadService,
			reloadRequired: !defaultServerLoaded || start != nil,
			start:          start,
		})
	}
	if err == nil {
		defaultServerLoaded = true
		defaultServerError = ""
	} else {
		defaultServerError = err.Error()
	}
	return err
}

// DefaultServerStatus reports whether this process successfully loaded the
// unknown-host guard and the latest installation error, if any.
func DefaultServerStatus() (bool, string) {
	defaultServerMu.Lock()
	defer defaultServerMu.Unlock()
	return defaultServerLoaded, defaultServerError
}

func ensureDefaultServer(ctx context.Context, env defaultServerEnvironment) error {
	if err := ensureDirs(env.sitesAvailable, env.sitesEnabled); err != nil {
		return err
	}
	certPath, keyPath, err := env.ensureCert()
	if err != nil {
		return fmt.Errorf("failed to prepare default HTTPS certificate: %w", err)
	}

	explicitConfig := []byte(renderDefaultServerConfig(certPath, keyPath, true))
	compatibilityConfig := []byte(renderDefaultServerConfig(certPath, keyPath, false))
	availablePath := filepath.Join(env.sitesAvailable, defaultSite)
	enabledPath := filepath.Join(env.sitesEnabled, defaultEnabledSite)
	legacyEnabledPath := filepath.Join(env.sitesEnabled, defaultSite)

	previousConfig, readErr := os.ReadFile(availablePath)
	hadPreviousConfig := readErr == nil
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("failed to read existing default Nginx config: %w", readErr)
	}
	if hadPreviousConfig && !bytes.Equal(previousConfig, explicitConfig) && !bytes.Equal(previousConfig, compatibilityConfig) && !bytes.Contains(previousConfig, []byte(managedHeader)) {
		return fmt.Errorf("refusing to overwrite unmanaged default Nginx config: %s", availablePath)
	}
	config := explicitConfig
	if bytes.Equal(previousConfig, compatibilityConfig) && !env.reloadRequired {
		config = compatibilityConfig
	}

	hadEnabledLink := false
	if _, err := os.Lstat(enabledPath); err == nil {
		target, err := os.Readlink(enabledPath)
		if err != nil {
			return fmt.Errorf("default Nginx config is not a symlink: %w", err)
		}
		if !symlinkPointsTo(enabledPath, target, availablePath) {
			return fmt.Errorf("default Nginx config points to an unmanaged target: %s", target)
		}
		hadEnabledLink = true
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to inspect default Nginx config link: %w", err)
	}
	hadLegacyEnabledLink := false
	legacyEnabledTarget := ""
	if legacyEnabledPath != enabledPath {
		if _, err := os.Lstat(legacyEnabledPath); err == nil {
			legacyEnabledTarget, err = os.Readlink(legacyEnabledPath)
			if err != nil {
				return fmt.Errorf("legacy default Nginx config is not a symlink: %w", err)
			}
			if !symlinkPointsTo(legacyEnabledPath, legacyEnabledTarget, availablePath) {
				return fmt.Errorf("legacy default Nginx config points to an unmanaged target: %s", legacyEnabledTarget)
			}
			hadLegacyEnabledLink = true
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("failed to inspect legacy default Nginx config link: %w", err)
		}
	}

	configModified := !bytes.Equal(previousConfig, config)
	createdEnabledLink := false
	migratedEnabledLink := false
	removedLegacyEnabledLink := false
	var referenceChanges []nginxConfigChange

	rollback := func() error {
		var rollbackErr error
		for i := len(referenceChanges) - 1; i >= 0; i-- {
			change := referenceChanges[i]
			if err := writeNginxFile(change.path, change.previous, change.mode); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if migratedEnabledLink {
			if err := os.Rename(enabledPath, legacyEnabledPath); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		} else if createdEnabledLink {
			if err := os.Remove(enabledPath); err != nil && !os.IsNotExist(err) {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if removedLegacyEnabledLink {
			if err := os.Symlink(legacyEnabledTarget, legacyEnabledPath); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if configModified && hadPreviousConfig {
			if err := os.WriteFile(availablePath, previousConfig, 0644); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		} else if configModified {
			if err := os.Remove(availablePath); err != nil && !os.IsNotExist(err) {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		return rollbackErr
	}

	rollbackError := func(operation string, operationErr error) error {
		if rollbackErr := rollback(); rollbackErr != nil {
			return fmt.Errorf("%s: %v (rollback failed: %v)", operation, operationErr, rollbackErr)
		}
		return fmt.Errorf("%s: %w", operation, operationErr)
	}

	writeConfig := func(contents []byte) error {
		return writeNginxFile(availablePath, contents, 0644)
	}
	if configModified {
		if err := writeConfig(config); err != nil {
			return fmt.Errorf("failed to install default Nginx config: %w", err)
		}
	}
	if !hadEnabledLink {
		if hadLegacyEnabledLink {
			if err := os.Rename(legacyEnabledPath, enabledPath); err != nil {
				return rollbackError("failed to move default Nginx guard after existing virtual hosts", err)
			}
			migratedEnabledLink = true
		} else {
			if err := os.Symlink(availablePath, enabledPath); err != nil {
				return rollbackError("failed to enable default Nginx config", err)
			}
			createdEnabledLink = true
		}
	} else if hadLegacyEnabledLink {
		if err := os.Remove(legacyEnabledPath); err != nil {
			return rollbackError("failed to remove duplicate legacy Nginx guard link", err)
		}
		removedLegacyEnabledLink = true
	}
	if fallbackRoot, ok := fallbackCertificateRoot(certPath, keyPath); ok {
		referenceChanges, err = migrateFallbackCertificateReferences(env.sitesAvailable, fallbackRoot, certPath, keyPath)
		if err != nil {
			return rollbackError("failed to migrate Nginx fallback certificate references", err)
		}
	}

	changed := configModified || createdEnabledLink || migratedEnabledLink || removedLegacyEnabledLink || len(referenceChanges) > 0
	if !changed && !env.reloadRequired {
		return nil
	}
	validationErr := env.validate(ctx)
	if validationErr != nil && bytes.Equal(config, explicitConfig) {
		if err := writeConfig(compatibilityConfig); err != nil {
			return rollbackError("failed to install compatibility Nginx guard", err)
		}
		config = compatibilityConfig
		configModified = !bytes.Equal(previousConfig, compatibilityConfig)
		validationErr = env.validate(ctx)
	}
	if validationErr != nil {
		return rollbackError("default Nginx config validation failed", validationErr)
	}
	if env.start != nil {
		return env.start(ctx)
	}
	if err := env.reload(ctx); err != nil {
		// Keep a valid guard installed. A later Nginx start or retry will load it.
		return fmt.Errorf("default Nginx config is valid and installed, but reload failed: %w", err)
	}
	return nil
}

func symlinkPointsTo(linkPath, target, expected string) bool {
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(linkPath), target)
	}
	return filepath.Clean(target) == filepath.Clean(expected)
}

func fallbackCertificateRoot(certPath, keyPath string) (string, bool) {
	certCurrent := filepath.Dir(certPath)
	keyCurrent := filepath.Dir(keyPath)
	if filepath.Base(certCurrent) != "current" || certCurrent != keyCurrent {
		return "", false
	}
	return filepath.Dir(certCurrent), true
}

func migrateFallbackCertificateReferences(availableDir, fallbackRoot, certPath, keyPath string) ([]nginxConfigChange, error) {
	entries, err := os.ReadDir(availableDir)
	if err != nil {
		return nil, err
	}
	certPattern := regexp.MustCompile(`(?m)^([ \t]*ssl_certificate[ \t]+)` + regexp.QuoteMeta(filepath.Clean(fallbackRoot)) + `/[^; \t\r\n]+([ \t]*;[^\r\n]*)$`)
	keyPattern := regexp.MustCompile(`(?m)^([ \t]*ssl_certificate_key[ \t]+)` + regexp.QuoteMeta(filepath.Clean(fallbackRoot)) + `/[^; \t\r\n]+([ \t]*;[^\r\n]*)$`)
	changes := make([]nginxConfigChange, 0)
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			continue
		}
		path := filepath.Join(availableDir, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return changes, err
		}
		previous, err := os.ReadFile(path)
		if err != nil {
			return changes, err
		}
		updated := certPattern.ReplaceAll(previous, []byte(`${1}`+certPath+`${2}`))
		updated = keyPattern.ReplaceAll(updated, []byte(`${1}`+keyPath+`${2}`))
		if bytes.Equal(previous, updated) {
			continue
		}
		mode := info.Mode().Perm()
		if err := writeNginxFile(path, updated, mode); err != nil {
			return changes, err
		}
		changes = append(changes, nginxConfigChange{path: path, previous: previous, mode: mode})
	}
	return changes, nil
}

func writeNginxFile(path string, contents []byte, mode os.FileMode) error {
	// A neighbouring name ending in .tmp may itself be a valid site.
	temporaryPath := filepath.Join(filepath.Dir(path), ".fluxo-config-"+rand.Text())
	file, err := os.OpenFile(temporaryPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	defer os.Remove(temporaryPath)
	_, err = file.Write(contents)
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(temporaryPath, path)
}

func renderDefaultServerConfig(certPath, keyPath string, explicitDefault bool) string {
	return renderDefaultServerConfigForPorts(certPath, keyPath, explicitDefault, 80, 443)
}

// RenderExistingDefaultServerConfig checks the current unknown-host guard
// without creating or rotating its certificate.
func RenderExistingDefaultServerConfig(explicitDefault bool) (string, error) {
	certPath, keyPath, err := sslservice.ExistingNginxFallbackCertificate()
	if err != nil {
		return "", err
	}
	return renderDefaultServerConfig(certPath, keyPath, explicitDefault), nil
}

func renderDefaultServerConfigForPorts(certPath, keyPath string, explicitDefault bool, httpPort, httpsPort int) string {
	defaultParameter := ""
	mode := "compatibility catch-all"
	serverName := `"" ~^.*$`
	if explicitDefault {
		defaultParameter = " default_server"
		mode = "explicit default"
		serverName = `""`
	}
	return fmt.Sprintf(`%s This file provides Fluxo's unknown-host guard.
# Mode: %s
# unmatched hostnames never fall through to a hosted website.
server {
    listen %d%s;
    listen [::]:%d%s;
    server_name %s;
    server_tokens off;
    access_log off;
    return 444;
}

server {
    listen %d ssl http2%s;
    listen [::]:%d ssl http2%s;
    server_name %s;
    server_tokens off;
    access_log off;

    ssl_certificate %s;
    ssl_certificate_key %s;
    ssl_protocols TLSv1.2 TLSv1.3;

    return 444;
}
`, managedHeader, mode, httpPort, defaultParameter, httpPort, defaultParameter, serverName, httpsPort, defaultParameter, httpsPort, defaultParameter, serverName, certPath, keyPath)
}

// GenerateConfig writes the site config, symlinks it, tests syntax, and reloads Nginx.
func GenerateConfig(domain, webRoot, phpVersion, appType string, appPort int, certPath, keyPath string, aliases ...string) error {
	hosts := make([]HostCertificate, 0, len(aliases)+1)
	hosts = append(hosts, HostCertificate{Domain: domain, CertPath: certPath, KeyPath: keyPath})
	for _, alias := range aliases {
		hosts = append(hosts, HostCertificate{Domain: alias, CertPath: certPath, KeyPath: keyPath})
	}
	return GenerateConfigWithHosts(domain, webRoot, phpVersion, appType, appPort, hosts)
}

// GenerateConfigWithHosts writes a site config with independent TLS state per hostname.
func GenerateConfigWithHosts(domain, webRoot, phpVersion, appType string, appPort int, hosts []HostCertificate) error {
	return GenerateConfigWithHostsNamed(domain, domain, domain, webRoot, phpVersion, appType, appPort, hosts)
}

// GenerateConfigWithHostsNamed keeps infrastructure names stable when a site's
// public primary domain changes.
func GenerateConfigWithHostsNamed(configName, phpFPMName, domain, webRoot, phpVersion, appType string, appPort int, hosts []HostCertificate) error {
	if err := EnsureDefaultServer(context.Background()); err != nil {
		return fmt.Errorf("failed to install Nginx unknown-host guard: %w", err)
	}
	config, err := RenderConfigWithHostsNamed(configName, phpFPMName, domain, webRoot, phpVersion, appType, appPort, hosts)
	if err != nil {
		return err
	}
	return InstallConfigNamed(context.Background(), configName, config)
}

// RenderConfigWithHostsNamed renders Fluxo's current generated vhost without
// replacing or reloading the live Nginx configuration.
func RenderConfigWithHostsNamed(configName, phpFPMName, domain, webRoot, phpVersion, appType string, appPort int, hosts []HostCertificate) (string, error) {
	if !validConfigName(configName) || !validConfigName(phpFPMName) {
		return "", fmt.Errorf("invalid site infrastructure name")
	}

	groups, needsFallback := groupHostCertificates(hosts)
	if len(groups) == 0 {
		groups = append(groups, hostGroup{domains: []string{domain}})
		needsFallback = true
	}

	fallbackCertPath := ""
	fallbackKeyPath := ""
	if needsFallback {
		var err error
		fallbackCertPath, fallbackKeyPath, err = sslservice.EnsureNginxFallbackCertificate()
		if err != nil {
			return "", fmt.Errorf("failed to prepare HTTPS guard: %w", err)
		}
	}

	config := renderHostGroupsWithPool(
		domain, webRoot, phpVersion, appType, appPort,
		phpFPMName, fallbackCertPath, fallbackKeyPath, groups,
	)

	return config, nil
}

// RenderExistingConfigWithHostsNamed renders the current contract using only
// existing assets. Unlike normal feature rendering it never creates a fallback
// certificate, so inspection can compare intent without changing the host.
func RenderExistingConfigWithHostsNamed(configName, phpFPMName, domain, webRoot, phpVersion, appType string, appPort int, hosts []HostCertificate) (string, error) {
	if !validConfigName(configName) || !validConfigName(phpFPMName) {
		return "", fmt.Errorf("invalid site infrastructure name")
	}
	groups, needsFallback := groupHostCertificates(hosts)
	if len(groups) == 0 {
		groups = append(groups, hostGroup{domains: []string{domain}})
		needsFallback = true
	}
	var certPath, keyPath string
	if needsFallback {
		var err error
		certPath, keyPath, err = sslservice.ExistingNginxFallbackCertificate()
		if err != nil {
			return "", err
		}
	}
	config := renderHostGroupsWithPool(domain, webRoot, phpVersion, appType, appPort, phpFPMName, certPath, keyPath, groups)
	return preserveTrafficConfig(productionTrafficEnvironment(), configName, config)
}

// InstallConfigNamed validates and activates a complete vhost. Validation
// failures restore the previous configuration before Nginx is reloaded.
func InstallConfigNamed(ctx context.Context, configName, config string) error {
	return installConfigNamed(ctx, configName, config, false)
}

// InstallConfigNamedTransactional also restores and reloads the previous
// working vhost if activation of a valid replacement cannot be confirmed.
func InstallConfigNamedTransactional(ctx context.Context, configName, config string) error {
	return installConfigNamed(ctx, configName, config, true)
}

func installConfigNamed(ctx context.Context, configName, config string, rollbackOnReloadFailure bool) error {
	if err := EnsureDefaultServer(ctx); err != nil {
		return fmt.Errorf("failed to install Nginx unknown-host guard: %w", err)
	}
	return installSiteConfigWithOptions(ctx, siteConfigEnvironment{
		sitesAvailable: sitesAvailable,
		sitesEnabled:   sitesEnabled,
		validate:       validateConfig,
		reload:         reloadService,
	}, configName, []byte(config), rollbackOnReloadFailure)
}

func installSiteConfig(ctx context.Context, env siteConfigEnvironment, domain string, config []byte) error {
	return installSiteConfigWithOptions(ctx, env, domain, config, false)
}

func installSiteConfigWithOptions(ctx context.Context, env siteConfigEnvironment, domain string, config []byte, rollbackOnReloadFailure bool) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	if env.sitesAvailable == sitesAvailable {
		updated, err := preserveTrafficConfig(productionTrafficEnvironment(), domain, string(config))
		if err != nil {
			return err
		}
		config = []byte(updated)
	}
	if !validConfigName(domain) {
		return fmt.Errorf("invalid Nginx site name")
	}
	if err := ensureDirs(env.sitesAvailable, env.sitesEnabled); err != nil {
		return err
	}

	availablePath := filepath.Join(env.sitesAvailable, domain)
	enabledPath := filepath.Join(env.sitesEnabled, domain)
	previousConfig, readErr := os.ReadFile(availablePath)
	hadPreviousConfig := readErr == nil
	previousMode := os.FileMode(0644)
	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("failed to read existing Nginx site config: %w", readErr)
	}
	if hadPreviousConfig {
		info, err := os.Lstat(availablePath)
		if err != nil {
			return fmt.Errorf("failed to inspect existing Nginx site config: %w", err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("existing Nginx site config is not a regular file")
		}
		previousMode = info.Mode().Perm()
	}

	previousTarget := ""
	hadEnabledLink := false
	if _, err := os.Lstat(enabledPath); err == nil {
		previousTarget, err = os.Readlink(enabledPath)
		if err != nil {
			return fmt.Errorf("enabled Nginx site is not a symlink: %w", err)
		}
		hadEnabledLink = true
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("failed to inspect enabled Nginx site: %w", err)
	}

	configModified := !bytes.Equal(previousConfig, config)
	linkModified := !hadEnabledLink || !symlinkPointsTo(enabledPath, previousTarget, availablePath)
	rollback := func() error {
		var rollbackErr error
		if linkModified {
			if hadEnabledLink {
				if err := ReplaceSymlink(previousTarget, enabledPath); err != nil {
					rollbackErr = errors.Join(rollbackErr, err)
				}
			} else if err := os.Remove(enabledPath); err != nil && !os.IsNotExist(err) {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		if configModified {
			if hadPreviousConfig {
				if err := writeNginxFile(availablePath, previousConfig, previousMode); err != nil {
					rollbackErr = errors.Join(rollbackErr, err)
				}
			} else if err := os.Remove(availablePath); err != nil && !os.IsNotExist(err) {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		return rollbackErr
	}
	rollbackError := func(operation string, operationErr error) error {
		if rollbackErr := rollback(); rollbackErr != nil {
			return fmt.Errorf("%s: %v (rollback failed: %v)", operation, operationErr, rollbackErr)
		}
		return fmt.Errorf("%s: %w", operation, operationErr)
	}

	if configModified {
		if err := writeNginxFile(availablePath, config, 0644); err != nil {
			return fmt.Errorf("failed to install Nginx site config: %w", err)
		}
	}
	if linkModified {
		if err := ReplaceSymlink(availablePath, enabledPath); err != nil {
			return rollbackError("failed to enable Nginx site config", err)
		}
	}
	if err := env.validate(ctx); err != nil {
		return rollbackError("Nginx site config validation failed", err)
	}
	if err := env.reload(ctx); err != nil {
		if rollbackOnReloadFailure {
			if rollbackErr := rollback(); rollbackErr != nil {
				return fmt.Errorf("Nginx reload failed: %v (rollback failed: %v)", err, rollbackErr)
			}
			if recoveryErr := env.reload(ctx); recoveryErr != nil {
				return fmt.Errorf("Nginx reload failed: %v (previous configuration was restored, but recovery reload failed: %v)", err, recoveryErr)
			}
			return fmt.Errorf("Nginx reload failed and the previous configuration was restored: %w", err)
		}
		// The new config is valid and remains ready for the next reload or start.
		return fmt.Errorf("Nginx site config is valid and installed, but reload failed: %w", err)
	}
	return nil
}

// ReplaceSymlink publishes a link atomically. Nginx includes sites-enabled/*,
// so an interrupted publication must leave only a hidden staging entry.
func ReplaceSymlink(target, path string) error {
	staged, err := stageSymlink(target, path)
	if err != nil {
		return err
	}
	if err := os.Rename(staged, path); err != nil {
		return errors.Join(err, os.Remove(staged))
	}
	return nil
}

func stageSymlink(target, path string) (string, error) {
	dir := filepath.Dir(path)
	// Go globbing in renewal and upgrade checks also matches dotfiles.
	// Stage outside the include tree, preserving atomic rename or failing closed.
	if filepath.Base(dir) == "sites-enabled" {
		dir = filepath.Dir(dir)
	}
	staged := filepath.Join(dir, ".fluxo-link-"+rand.Text())
	if err := os.Symlink(target, staged); err != nil {
		return "", err
	}
	return staged, nil
}

func renderHostGroups(domain, webRoot, phpVersion, appType string, appPort int, fallbackCertPath, fallbackKeyPath string, groups []hostGroup) string {
	return renderHostGroupsWithPool(domain, webRoot, phpVersion, appType, appPort, domain, fallbackCertPath, fallbackKeyPath, groups)
}

func renderHostGroupsWithPool(domain, webRoot, phpVersion, appType string, appPort int, phpFPMName, fallbackCertPath, fallbackKeyPath string, groups []hostGroup) string {
	var config strings.Builder
	for i, group := range groups {
		if i > 0 {
			config.WriteString("\n")
		}
		if group.rejectTLS {
			config.WriteString(renderRejectedHost(domain, webRoot, phpVersion, phpFPMName, appType, appPort, group))
		} else if group.redirectTo != "" {
			config.WriteString(renderRedirectHost(
				domain, webRoot, group.redirectTo, group.certPath, group.keyPath,
				fallbackCertPath, fallbackKeyPath, group.domains,
			))
		} else {
			config.WriteString(renderSiteTemplateWithPool(
				domain, webRoot, phpVersion, phpFPMName, appType, appPort,
				group.certPath, group.keyPath, fallbackCertPath, fallbackKeyPath, group.domains,
			))
		}
	}
	return config.String()
}

func groupHostCertificates(hosts []HostCertificate) ([]hostGroup, bool) {
	groups := make([]hostGroup, 0)
	groupIndexes := make(map[string]int)
	needsFallback := false
	for _, host := range hosts {
		host.Domain = strings.TrimSpace(host.Domain)
		if host.Domain == "" {
			continue
		}
		if host.CertPath == "" || host.KeyPath == "" {
			host.CertPath = ""
			host.KeyPath = ""
			if !host.RejectTLS {
				needsFallback = true
			}
		}
		host.RedirectTo = strings.TrimSpace(host.RedirectTo)
		key := fmt.Sprint(host.RejectTLS) + host.CertPath + "\x00" + host.KeyPath + "\x00" + host.RedirectTo
		index, exists := groupIndexes[key]
		if !exists {
			index = len(groups)
			groupIndexes[key] = index
			groups = append(groups, hostGroup{rejectTLS: host.RejectTLS, certPath: host.CertPath, keyPath: host.KeyPath, redirectTo: host.RedirectTo})
		}
		groups[index].domains = append(groups[index].domains, host.Domain)
	}
	return groups, needsFallback
}

// DisableConfig removes a site's enabled symlink and reloads Nginx. The returned
// function restores the symlink if a later deletion step fails.
func DisableConfig(ctx context.Context, domain string) (func(context.Context) error, error) {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	noop := func(context.Context) error { return nil }
	if !validConfigName(domain) {
		return noop, fmt.Errorf("invalid Nginx site name")
	}

	enabledPath := filepath.Join(sitesEnabled, domain)
	target, err := os.Readlink(enabledPath)
	if os.IsNotExist(err) {
		return noop, nil
	}
	if err != nil {
		return noop, fmt.Errorf("enabled Nginx site is not a symlink: %w", err)
	}
	if err := os.Remove(enabledPath); err != nil {
		return noop, fmt.Errorf("failed to disable Nginx site: %w", err)
	}

	restore := func(restoreCtx context.Context) error {
		if _, err := os.Lstat(enabledPath); err == nil {
			return fmt.Errorf("cannot restore Nginx site: enabled path already exists")
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("failed to inspect disabled Nginx site: %w", err)
		}
		if err := os.Symlink(target, enabledPath); err != nil {
			return fmt.Errorf("failed to restore Nginx site symlink: %w", err)
		}
		if err := reloadUnlocked(restoreCtx); err != nil {
			return fmt.Errorf("restored Nginx site but reload failed: %w", err)
		}
		return nil
	}

	if err := reloadUnlocked(ctx); err != nil {
		if restoreErr := restore(ctx); restoreErr != nil {
			return noop, fmt.Errorf("failed to disable Nginx site: %v (rollback failed: %v)", err, restoreErr)
		}
		return noop, fmt.Errorf("failed to disable Nginx site: %w", err)
	}
	return func(restoreCtx context.Context) error {
		configurationMu.Lock()
		defer configurationMu.Unlock()
		return restore(restoreCtx)
	}, nil
}

// RemoveConfigFiles removes a disabled site's Nginx configuration files.
func RemoveConfigFiles(domain string) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	if err := TrafficRecoveryReady(); err != nil {
		return err
	}
	if !validConfigName(domain) {
		return fmt.Errorf("invalid Nginx site name")
	}
	var cleanupErr error
	for _, path := range []string{
		filepath.Join(sitesEnabled, domain),
		filepath.Join(sitesAvailable, domain),
	} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			cleanupErr = errors.Join(cleanupErr, err)
		}
	}
	if cleanupErr != nil {
		return fmt.Errorf("failed to remove Nginx site files: %w", cleanupErr)
	}
	return nil
}

func validConfigName(domain string) bool {
	return domain != "" && domain != "." && domain != ".." && filepath.Base(domain) == domain && !strings.ContainsAny(domain, `/\\`)
}

func validateConfig(ctx context.Context) error {
	if _, err := os.Stat(nginxBinaryPath); os.IsNotExist(err) {
		return nil
	}
	_, err := syscmd.Run(ctx, 10*time.Second, "nginx", "-t")
	if err != nil {
		return fmt.Errorf("nginx config test failed: %w", err)
	}
	return nil
}

func reloadService(ctx context.Context) error {
	_, err := syscmd.Run(ctx, 10*time.Second, "systemctl", "reload", "nginx")
	if err != nil {
		return fmt.Errorf("nginx reload failed: %w", err)
	}
	return nil
}

// Reload tests Nginx config and gracefully reloads if valid.
func Reload(ctx context.Context) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	return reloadUnlocked(ctx)
}

func reloadUnlocked(ctx context.Context) error {
	if err := ensureDefaultServerProduction(ctx); err != nil {
		return fmt.Errorf("failed to install Nginx unknown-host guard: %w", err)
	}
	if err := validateConfig(ctx); err != nil {
		return err
	}
	return reloadService(ctx)
}

// ReloadExisting serializes validation and reload without provisioning the
// default server or any absent site. Restoration paths use it to preserve their
// existing disk contract while sharing the traffic publication lock.
func ReloadExisting(ctx context.Context) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	if err := TrafficRecoveryReady(); err != nil {
		return err
	}
	if err := validateConfig(ctx); err != nil {
		return err
	}
	return reloadService(ctx)
}
