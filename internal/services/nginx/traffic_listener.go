package nginx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
)

func (env trafficEnvironment) socketDirectory() string {
	if env.strict {
		return "/run/fluxo-traffic"
	}
	return filepath.Join(env.stateDir, "run")
}

// Certificate renewal snapshots all entries in each include directory.
// Keep Nginx-owned sockets outside that set: a reload can retire them.
func (env trafficEnvironment) probeDirectory() string {
	return filepath.Join(env.socketDirectory(), "config")
}

func (env trafficEnvironment) ensureProbeDirectories() error {
	if err := trafficEnsurePrivateDirectory(env.socketDirectory(), env.strict); err != nil {
		return err
	}
	return trafficEnsurePrivateDirectory(env.probeDirectory(), env.strict)
}

// Only a publication or rollback needs a listener. A fresh address also
// prevents a worker from a prior reload satisfying a rollback probe.
func stageTrafficProbe(env trafficEnvironment, operation string) (string, func(), error) {
	dir := env.probeDirectory()
	if err := env.ensureProbeDirectories(); err != nil {
		return "", nil, err
	}
	nonce, err := newTrafficOperation()
	if err != nil {
		return "", nil, err
	}
	socket := filepath.Join(env.socketDirectory(), nonce[:16]+".sock")
	name := operation + ".conf"
	path := filepath.Join(dir, name)
	if err := writeTrafficFile(path, []byte(trafficProbeServer(socket, operation)), 0600, env.strict); err != nil {
		return "", nil, err
	}
	// Nginx owns the socket until its next reload or shutdown. Never unlink it.
	return socket, func() {
		if err := removeTrafficFile(dir, name, env.strict); err != nil {
			log.Printf("Warning: could not retire temporary Nginx traffic probe: %v", err)
		}
	}, nil
}

// MigrateTrafficListener also handles disabled collection and a failed Nginx
// master. No reload or service start is needed to make the next boot safe.
func MigrateTrafficListener(ctx context.Context) error {
	configurationMu.Lock()
	defer configurationMu.Unlock()
	return migrateTrafficOnStartup(ctx, productionTrafficEnvironment())
}

func migrateTrafficOnStartup(ctx context.Context, env trafficEnvironment) error {
	if _, err := os.Lstat(env.httpPath); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := trafficRecoveryReady(env); err != nil {
		return err
	}
	lock, err := lockTrafficState(ctx, env)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := trafficRecoveryReady(env); err != nil {
		return err
	}
	state, err := readTrafficState(env)
	if err != nil {
		return err
	}
	return migrateTrafficListener(ctx, env, state)
}

func migrateTrafficListener(ctx context.Context, env trafficEnvironment, state trafficState) error {
	raw, mode, err := readTrafficFile(env.httpPath, env.strict, true)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// Disabled analytics does not reapply on boot. Retained renewal helpers
	// still require an existing directory for the optional include.
	if state.Operation != "" && bytes.Equal(raw, []byte(renderTrafficHTTP(state.Sites, env.probeDirectory(), state.Operation))) {
		return env.ensureProbeDirectories()
	}
	legacy := filepath.Join(env.stateDir, "control.sock")
	if !bytes.Contains(raw, []byte("listen unix:"+legacy)) {
		return nil
	}
	if state.Operation == "" || !bytes.Equal(raw, []byte(trafficHTTPBase(state.Sites)+trafficProbeServer(legacy, state.Operation))) {
		return errors.New("refusing to migrate modified Nginx traffic configuration")
	}
	if err := env.ensureProbeDirectories(); err != nil {
		return err
	}
	change := trafficChange{Path: env.httpPath, Before: raw, After: []byte(renderTrafficHTTP(state.Sites, env.probeDirectory(), state.Operation)), Mode: uint32(mode), GID: trafficFileGroup(env.httpPath)}
	if err := applyTrafficChange(env, change, false); err != nil {
		return err
	}
	if err := env.validate(ctx); err != nil {
		return errors.Join(fmt.Errorf("validate migrated Nginx traffic configuration: %w", err), applyTrafficChange(env, change, true))
	}
	return nil
}
