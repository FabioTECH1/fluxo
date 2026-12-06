package server

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"time"

	"fluxo/internal/config"
	"fluxo/internal/database"
	"fluxo/internal/services/mysql"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/postgres"
)

// handleGetEngines returns a list of installed database engines.
func (s *Server) handleGetEngines() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		engines := []string{}

		if _, err := exec.LookPath("mysql"); err == nil {
			engines = append(engines, "mysql")
		}

		if _, err := exec.LookPath("psql"); err == nil {
			engines = append(engines, "postgres")
		}

		if _, err := exec.LookPath("redis-server"); err == nil {
			engines = append(engines, "redis")
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(engines)
	}
}

// syncDatabaseCredentials ensures the fluxo admin user exists with stored passwords.
func syncDatabaseCredentials(engine string) error {
	time.Sleep(5 * time.Second)
	switch engine {
	case "mysql":
		var mysqlPass string
		if err := database.DB.QueryRow("SELECT fluxo_mysql_password FROM users ORDER BY id ASC LIMIT 1").Scan(&mysqlPass); err != nil {
			return err
		}
		mysqlPass = config.Decrypt(mysqlPass)
		if mysqlPass == "" {
			return fmt.Errorf("MySQL administrator password is empty")
		}
		return mysql.SyncAdminUser(mysqlPass)
	case "postgres":
		var postgresPass string
		if err := database.DB.QueryRow("SELECT fluxo_postgres_password FROM users ORDER BY id ASC LIMIT 1").Scan(&postgresPass); err != nil {
			return err
		}
		postgresPass = config.Decrypt(postgresPass)
		if postgresPass == "" {
			return fmt.Errorf("PostgreSQL administrator password is empty")
		}
		if err := postgres.SyncAdminRole(postgresPass); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unsupported database engine %q", engine)
	}
	return nil
}

func markEngineCredentialsPending(engine string) error {
	_, err := database.DB.Exec(`UPDATE users SET
		pending_new_password_engine = CASE
			WHEN pending_new_password_engine = '' THEN ?
			WHEN instr(',' || pending_new_password_engine || ',', ',' || ? || ',') = 0
				THEN pending_new_password_engine || ',' || ?
			ELSE pending_new_password_engine
		END,
		credentials_generation = credentials_generation + 1,
		credentials_download_generation = -1
		WHERE id = (SELECT id FROM users ORDER BY id ASC LIMIT 1)`, engine, engine, engine)
	return err
}

type requestAPTLifecycleKey struct{}

type requestAPTLifecycle struct {
	lease    *packages.APTLifecycle
	detached bool
}

func requestUsesAPTCustody(r *http.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case "/api/v1/server/engines/mysql/install", "/api/v1/server/engines/postgres/install", "/api/v1/server/engines/redis/install",
		"/api/v1/server/python/install":
		return true
	}
	return false
}

func (a *requestAPTLifecycle) closeRequest() {
	if !a.detached {
		a.lease.Close()
	}
}

func serverAPTLifecycle(ctx context.Context) (*requestAPTLifecycle, bool, error) {
	if authority, ok := ctx.Value(requestAPTLifecycleKey{}).(*requestAPTLifecycle); ok {
		return authority, false, nil
	}
	lease, err := packages.AcquireAPTLifecycle(ctx)
	if err != nil {
		return nil, false, err
	}
	return &requestAPTLifecycle{lease: lease}, true, nil
}

func (s *Server) handleInstallMySQL() http.HandlerFunc {
	return s.installEngine("mysql", "mysql", "mariadb-server")
}

func (s *Server) handleInstallPostgres() http.HandlerFunc {
	return s.installEngine("postgres", "psql", "postgresql")
}

func (s *Server) handleInstallRedis() http.HandlerFunc {
	return s.installEngine("redis", "redis-server", "redis-server")
}

func (s *Server) installEngine(engine, binary, dependency string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := exec.LookPath(binary); err == nil {
			w.WriteHeader(http.StatusOK)
			return
		}
		admission, cancelAdmission := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancelAdmission()
		authority, local, err := serverAPTLifecycle(admission)
		if err != nil {
			runtimeMutationLeaseError(w, err)
			return
		}
		if local {
			defer authority.closeRequest()
		}
		apt, err := packages.AcquireAPT(admission, authority.lease)
		if err != nil {
			runtimeMutationLeaseError(w, err)
			return
		}
		if err := admission.Err(); err != nil {
			apt.Close()
			runtimeMutationLeaseError(w, err)
			return
		}
		// The handler now owns both leases. The middleware and any local
		// fallback must leave both with the accepted native operation.
		authority.detached = true
		w.WriteHeader(http.StatusAccepted)
		go func() {
			defer authority.lease.Close()
			defer apt.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()

			if _, err := apt.Run(ctx, 10*time.Minute, "update"); err != nil {
				log.Printf("Package metadata refresh for %s returned: %v", engine, err)
			}
			if _, err := apt.Run(ctx, 10*time.Minute, "install", "-y", dependency); err != nil {
				log.Printf("Package setup for %s failed: %v", engine, err)
				return
			}
			if engine != "redis" {
				if err := syncDatabaseCredentials(engine); err != nil {
					log.Printf("%s installed but credential sync failed: %v", engine, err)
				} else if err := markEngineCredentialsPending(engine); err != nil {
					log.Printf("%s installed but one-time credentials could not be queued: %v", engine, err)
				}
			}
		}()
	}
}
