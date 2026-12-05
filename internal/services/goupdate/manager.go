package goupdate

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"go/version"
	"log"
	"os"
	"sync"
	"time"

	"fluxo/internal/database"
	"fluxo/internal/services/gotoolchain"
	"fluxo/internal/services/laravelgo"
	"fluxo/internal/services/packages"
	"fluxo/internal/services/scheduler"

	"github.com/google/uuid"
)

var (
	ErrBusy    = errors.New("a build or maintenance operation is in progress")
	ErrChanged = errors.New("the Go review is stale; check again and review a new plan")
	ErrInvalid = errors.New("invalid Go toolchain operation")
)

const (
	checkInterval  = 24 * time.Hour
	reviewDuration = 10 * time.Minute
	workerLimit    = 6 * time.Minute
)

type Manager struct {
	checkMu        sync.Mutex
	reviewMu       sync.Mutex
	fetch          func(context.Context) ([]gotoolchain.Release, error)
	stage          func(context.Context, gotoolchain.Release) (preparedCompiler, error)
	admit          func(context.Context) (func(), error)
	resolve        func(string) (laravelgo.Selection, error)
	inspectRemoval func(string) (gotoolchain.Removal, error)
	moveRemoval    func(string, gotoolchain.Removal) error
	finishRemoval  func(string, gotoolchain.Removal, bool) error
	lockBuild      func(context.Context) (func(), error)
}

type preparedCompiler interface {
	Publish(context.Context) (gotoolchain.Installed, error)
	Close()
}

func New() *Manager {
	return &Manager{
		fetch: gotoolchain.Published,
		stage: func(ctx context.Context, r gotoolchain.Release) (preparedCompiler, error) {
			return gotoolchain.Stage(ctx, r)
		},
		admit:          admitHost,
		resolve:        laravelgo.ManagedSelection,
		inspectRemoval: gotoolchain.InspectRemoval,
		moveRemoval:    gotoolchain.MoveForRemoval,
		finishRemoval:  gotoolchain.FinishRemoval,
		lockBuild:      packages.GoBuild,
	}
}

type Snapshot struct {
	CheckedAt   int64                 `json:"checked_at"`
	AttemptedAt int64                 `json:"attempted_at"`
	Releases    []gotoolchain.Release `json:"releases"`
	Error       string                `json:"error,omitempty"`
}

type Site struct {
	ID       int    `json:"id"`
	Domain   string `json:"domain"`
	Version  string `json:"version,omitempty"`
	Previous string `json:"previous,omitempty"`
	Source   string `json:"source"`
	Pinned   bool   `json:"pinned"`

	path      string
	selection laravelgo.Selection
	previous  laravelgo.Selection
}

type Status struct {
	Snapshot  Snapshot                `json:"snapshot"`
	Installed []gotoolchain.Installed `json:"installed"`
	Sites     []Site                  `json:"sites"`
	Default   string                  `json:"default_version"`
	Source    string                  `json:"default_source"`
	Operation *Operation              `json:"operation,omitempty"`
}

func snapshot() (Snapshot, error) {
	var s Snapshot
	var data string
	err := database.DB.QueryRow("SELECT checked_at,attempted_at,releases,error FROM go_toolchain_snapshots WHERE id=1").Scan(&s.CheckedAt, &s.AttemptedAt, &data, &s.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return Snapshot{Releases: []gotoolchain.Release{}}, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal([]byte(data), &s.Releases)
}

func (m *Manager) Check(ctx context.Context) (Snapshot, error) {
	if !m.checkMu.TryLock() {
		return Snapshot{}, ErrBusy
	}
	defer m.checkMu.Unlock()
	s, err := snapshot()
	if err != nil {
		return s, err
	}
	s.AttemptedAt = time.Now().Unix()
	releases, fetchErr := m.fetch(ctx)
	if fetchErr == nil {
		s.CheckedAt, s.Releases, s.Error = s.AttemptedAt, releases, ""
	} else {
		s.Error = "Could not verify official Go release metadata."
		log.Printf("Go compiler metadata check failed: %v", fetchErr)
	}
	raw, err := json.Marshal(s.Releases)
	if err != nil {
		return s, err
	}
	_, err = database.DB.Exec(`INSERT INTO go_toolchain_snapshots(id,checked_at,attempted_at,releases,error) VALUES(1,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET checked_at=excluded.checked_at,attempted_at=excluded.attempted_at,
		releases=excluded.releases,error=excluded.error`, s.CheckedAt, s.AttemptedAt, raw, s.Error)
	return s, err
}

func (m *Manager) Start(ctx context.Context) {
	go func() {
		timer := time.NewTimer(30 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-timer.C:
				m.recoverExpired(ctx)
				if laravelgo.Enabled() {
					s, err := snapshot()
					if err == nil && now.Unix()-s.AttemptedAt >= int64(checkInterval/time.Second) {
						if _, err := m.Check(ctx); err != nil {
							log.Printf("Could not record daily Go compiler check: %v", err)
						}
					}
				}
				timer.Reset(time.Minute)
			}
		}
	}()
}

func (m *Manager) recoverExpired(ctx context.Context) {
	var expired bool
	cutoff := time.Now().Add(-workerLimit - time.Minute).Unix()
	pending, pendingErr := gotoolchain.PendingRemovals()
	if err := database.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM go_toolchain_operations WHERE status='running' AND created_at<?)", cutoff).Scan(&expired); err != nil || !expired && (pendingErr != nil || len(pending) == 0) {
		return
	}
	release, err := m.admit(ctx)
	if err != nil {
		return
	}
	defer release()
	_, err = database.DB.Exec(`UPDATE go_toolchain_operations SET status='interrupted',
		error='Go compiler operation interrupted. Review the installed versions and try again.',completed_at=?
		WHERE status='running' AND created_at<?`, time.Now().Unix(), cutoff)
	if err == nil {
		if expired {
			gotoolchain.CleanExpiredStages(time.Now().Add(-workerLimit - time.Minute))
		}
		if len(pending) != 0 {
			lease, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if unlock, err := m.lockBuild(lease); err == nil {
				defer unlock()
				if packages.GoBuildIdle() == nil {
					m.recoverRemovals(pending)
				}
			}
		}
	}
}

func ReadStatus(ctx context.Context) (Status, error) {
	s, err := snapshot()
	if err != nil {
		return Status{}, err
	}
	result := Status{Snapshot: s}
	result.Installed, result.Sites, result.Default, result.Source, _, err = buildState(ctx)
	if err != nil {
		return result, err
	}
	op, err := scanOperation(database.DB.QueryRow("SELECT " + opColumns + " FROM go_toolchain_operations ORDER BY rowid DESC LIMIT 1"))
	if errors.Is(err, sql.ErrNoRows) {
		return result, nil
	}
	result.Operation = &op
	return result, err
}

func buildState(ctx context.Context) ([]gotoolchain.Installed, []Site, string, string, string, error) {
	installed, err := gotoolchain.InstalledVersions()
	if err != nil {
		return nil, nil, "", "", "", err
	}
	fallback, err := laravelgo.DefaultSelection(ctx, database.DB)
	if err != nil {
		// Preserve an unavailable legacy compiler as unconfigured until a site
		// selection is explicitly reviewed. Never fall through to a newer go.
		fallback = laravelgo.Unconfigured
	}
	rows, err := database.DB.Query(`SELECT s.id,s.domain,s.path,COALESCE(c.selection,''),COALESCE(c.previous,'')
		FROM sites s LEFT JOIN go_site_compilers c ON c.site_id=s.id
		WHERE s.app_type='laravel-go' AND COALESCE(s.deletion_status,'')='' ORDER BY s.id`)
	if err != nil {
		return nil, nil, "", "", "", err
	}
	defer rows.Close()
	sites := make([]Site, 0)
	hash := sha256.New()
	e := json.NewEncoder(hash)
	if err = e.Encode([]any{fallback, installed}); err != nil {
		return nil, nil, "", "", "", err
	}
	for rows.Next() {
		var s Site
		var current, previous string
		if err := rows.Scan(&s.ID, &s.Domain, &s.path, &current, &previous); err != nil {
			return nil, nil, "", "", "", err
		}
		s.Pinned = current != ""
		if s.Pinned {
			if err := json.Unmarshal([]byte(current), &s.selection); err != nil {
				return nil, nil, "", "", "", err
			}
		} else {
			s.selection = laravelgo.ExistingSelection(fallback, s.path)
		}
		if previous != "" {
			if err := json.Unmarshal([]byte(previous), &s.previous); err != nil {
				return nil, nil, "", "", "", err
			}
		}
		s.Version, s.Source, s.Previous = s.selection.Version, s.selection.Source, s.previous.Version
		if err := e.Encode([]any{s.ID, s.Domain, s.path, s.Pinned, s.selection, s.previous}); err != nil {
			return nil, nil, "", "", "", err
		}
		sites = append(sites, s)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, "", "", "", err
	}
	return installed, sites, fallback.Version, fallback.Source, hex.EncodeToString(hash.Sum(nil)), nil
}

type ReviewRequest struct {
	Action  string `json:"action"`
	Version string `json:"version,omitempty"`
	SiteID  int    `json:"site_id,omitempty"`
}

type Plan struct {
	ID           string                 `json:"id"`
	Request      ReviewRequest          `json:"request"`
	Release      *gotoolchain.Release   `json:"release,omitempty"`
	Current      string                 `json:"current_version"`
	Candidate    string                 `json:"candidate_version"`
	NextDefault  string                 `json:"next_default_version,omitempty"`
	Sites        []Site                 `json:"sites"`
	Requirements laravelgo.Requirements `json:"requirements"`
	StateHash    string                 `json:"state_hash"`
	ExpiresAt    int64                  `json:"expires_at"`
	removal      *gotoolchain.Removal
}

type storedPlan struct {
	Plan
	Removal *gotoolchain.Removal `json:"removal,omitempty"`
}

func (m *Manager) Review(ctx context.Context, request ReviewRequest) (Plan, error) {
	m.reviewMu.Lock()
	defer m.reviewMu.Unlock()
	plan, err := m.review(ctx, request)
	if err != nil {
		return plan, err
	}
	plan.ID, plan.ExpiresAt = uuid.NewString(), time.Now().Add(reviewDuration).Unix()
	raw, err := json.Marshal(storedPlan{Plan: plan, Removal: plan.removal})
	if err != nil {
		return Plan{}, err
	}
	_, err = database.DB.Exec("INSERT INTO go_toolchain_plans(id,expires_at,payload) VALUES(?,?,?)", plan.ID, plan.ExpiresAt, raw)
	return plan, err
}

func (m *Manager) review(ctx context.Context, r ReviewRequest) (Plan, error) {
	var p Plan
	if r.Action != "install" && r.Action != "select" && r.Action != "restore" && r.Action != "default" && r.Action != "remove" {
		return p, ErrInvalid
	}
	if r.Action == "restore" {
		if r.Version != "" || r.SiteID < 1 {
			return p, ErrInvalid
		}
	} else if !gotoolchain.CompatibleVersion(r.Version) || (r.Action != "select" && r.SiteID != 0) || r.Action == "select" && r.SiteID < 1 {
		return p, ErrInvalid
	}
	_, sites, current, source, hash, err := buildState(ctx)
	if err != nil {
		return p, err
	}
	p.Request, p.Current, p.StateHash = r, current, hash
	if r.Action == "remove" {
		if err := checkRemovalReferences(ctx, r.Version, current, sites); err != nil {
			return p, err
		}
		target, err := m.inspectRemoval(r.Version)
		if err != nil {
			return p, err
		}
		p.removal, p.Candidate, p.Sites = &target, r.Version, sites
		return p, nil
	}
	if r.Action == "install" {
		if err := checkPendingRemoval(r.Version); err != nil {
			return p, err
		}
		s, err := snapshot()
		if err != nil {
			return p, err
		}
		if s.Error != "" || time.Now().Unix()-s.CheckedAt >= int64(checkInterval/time.Second) {
			return p, ErrChanged
		}
		for _, release := range s.Releases {
			if release.Version == r.Version {
				p.Release, p.Candidate, p.Sites = &release, release.Version, sites
				p.NextDefault = p.DefaultAfter(source)
				return p, nil
			}
		}
		return p, ErrChanged
	}
	if r.Action == "default" {
		if _, err := m.resolve(r.Version); err != nil {
			return p, err
		}
		if source == "managed" && current == r.Version {
			return p, errors.New("this compiler is already the default for new sites")
		}
		p.Candidate, p.NextDefault, p.Sites = r.Version, r.Version, sites
		return p, nil
	}
	for _, s := range sites {
		if s.ID != r.SiteID {
			continue
		}
		if r.Action == "restore" {
			err = s.previous.Validate()
			p.Candidate = s.previous.Version
		} else {
			var selected laravelgo.Selection
			selected, err = m.resolve(r.Version)
			if err == nil && selected == s.selection {
				return p, errors.New("this site already uses the selected compiler")
			}
			p.Candidate = r.Version
		}
		if err != nil {
			return p, err
		}
		p.Current, p.Sites = s.Version, []Site{s}
		p.Requirements, err = laravelgo.SourceRequirements(s.path)
		if err != nil {
			return p, err
		}
		if err = p.Requirements.Check(p.Candidate); err != nil {
			return p, err
		}
		return p, nil
	}
	return p, ErrInvalid
}

type Operation struct {
	ID          string `json:"id"`
	RequestID   string `json:"request_id"`
	PlanID      string `json:"plan_id"`
	Status      string `json:"status"`
	Error       string `json:"error,omitempty"`
	CreatedAt   int64  `json:"created_at"`
	CompletedAt int64  `json:"completed_at,omitempty"`
}

const opColumns = "id,request_id,plan_id,status,error,created_at,completed_at"

func scanOperation(row *sql.Row) (Operation, error) {
	var o Operation
	err := row.Scan(&o.ID, &o.RequestID, &o.PlanID, &o.Status, &o.Error, &o.CreatedAt, &o.CompletedAt)
	return o, err
}

func GetOperation(id string) (Operation, error) {
	return scanOperation(database.DB.QueryRow("SELECT "+opColumns+" FROM go_toolchain_operations WHERE id=?", id))
}

func getPlan(id string) (Plan, error) {
	var p Plan
	var raw string
	err := database.DB.QueryRow("SELECT payload FROM go_toolchain_plans WHERE id=? AND expires_at>?", id, time.Now().Unix()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrChanged
	}
	if err != nil {
		return p, err
	}
	return decodePlan(raw)
}

func decodePlan(raw string) (Plan, error) {
	var stored storedPlan
	err := json.Unmarshal([]byte(raw), &stored)
	stored.Plan.removal = stored.Removal
	return stored.Plan, err
}

func (m *Manager) Apply(ctx context.Context, planID, requestID string) (Operation, error) {
	if os.Geteuid() != 0 || os.Getenv("FLUXO_ENV") != "prod" {
		return Operation{}, errors.New("Go compiler changes require the installed root panel")
	}
	if uuid.Validate(planID) != nil || uuid.Validate(requestID) != nil {
		return Operation{}, ErrInvalid
	}
	prior, err := scanOperation(database.DB.QueryRow("SELECT "+opColumns+" FROM go_toolchain_operations WHERE request_id=?", requestID))
	if err == nil {
		if prior.PlanID != planID {
			return Operation{}, ErrChanged
		}
		return prior, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Operation{}, err
	}
	plan, err := getPlan(planID)
	if err != nil {
		return Operation{}, err
	}
	if err = checkBuilds(plan.Request.SiteID); err != nil {
		return Operation{}, err
	}
	op := Operation{ID: uuid.NewString(), PlanID: planID, RequestID: requestID, Status: "running", CreatedAt: time.Now().Unix()}
	_, err = database.DB.ExecContext(ctx, `INSERT INTO go_toolchain_operations(id,request_id,plan_id,status,created_at)
		 VALUES(?,?,?,?,?)`, op.ID, op.RequestID, op.PlanID, op.Status, op.CreatedAt)
	if err != nil {
		if previous, e := scanOperation(database.DB.QueryRow("SELECT "+opColumns+" FROM go_toolchain_operations WHERE request_id=?", requestID)); e == nil && previous.PlanID == planID {
			return previous, nil
		}
		log.Printf("Could not claim Go compiler operation: %v", err)
		return Operation{}, ErrBusy
	}
	go m.run(op, plan)
	return op, nil
}

func (m *Manager) run(op Operation, p Plan) {
	ctx, cancel := context.WithTimeout(context.Background(), workerLimit)
	defer cancel()
	err := m.applyPlan(ctx, op, p)
	if err == nil {
		return
	}
	message := err.Error()
	log.Printf("Go compiler operation %s failed: %v", op.ID, err)
	if _, e := database.DB.Exec("UPDATE go_toolchain_operations SET status='failed',error=?,completed_at=? WHERE id=? AND status='running'", message, time.Now().Unix(), op.ID); e != nil {
		log.Printf("Could not record Go compiler failure: %v", e)
	}
}

func (m *Manager) applyPlan(ctx context.Context, op Operation, p Plan) error {
	if err := m.revalidate(ctx, p); err != nil {
		return err
	}
	var staged preparedCompiler
	if p.Release != nil {
		releases, err := m.fetch(ctx)
		if err != nil {
			return err
		}
		found := false
		for _, r := range releases {
			if r == *p.Release {
				found = true
				break
			}
		}
		if !found {
			return ErrChanged
		}
		staged, err = m.stage(ctx, *p.Release)
		if err != nil {
			return err
		}
		defer staged.Close()
	}
	release, err := m.admit(ctx)
	if err != nil {
		return err
	}
	defer release()
	if p.Request.Action == "remove" {
		return m.applyRemoval(ctx, op, p)
	}
	if err = m.revalidate(ctx, p); err != nil {
		return err
	}
	if err = checkBuilds(p.Request.SiteID); err != nil {
		return err
	}
	_, sites, _, _, hash, err := buildState(ctx)
	if err != nil {
		return err
	}
	if hash != p.StateHash {
		return ErrChanged
	}
	for _, site := range sites {
		if !site.Pinned && (p.Request.SiteID == 0 || site.ID == p.Request.SiteID) {
			if err = laravelgo.SaveInitialSelection(database.DB, site.ID, site.selection); err != nil {
				return err
			}
		}
	}
	if staged != nil {
		if _, err = staged.Publish(ctx); err != nil {
			return err
		}
	}
	return m.finishOperation(ctx, op, p, sites)
}

func (m *Manager) finishOperation(ctx context.Context, op Operation, p Plan, sites []Site) error {
	// Resolve the exact compiler before opening the SQLite write transaction.
	var selected laravelgo.Selection
	var current laravelgo.Selection
	if p.Request.SiteID != 0 {
		for _, site := range sites {
			if site.ID != p.Request.SiteID {
				continue
			}
			var err error
			current = site.selection
			if p.Request.Action == "restore" {
				selected = site.previous
			} else {
				selected, err = m.resolve(p.Candidate)
			}
			if err != nil {
				return err
			}
		}
	}
	tx, err := database.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if p.Request.SiteID != 0 {
		if err = laravelgo.SwitchSelection(tx, p.Request.SiteID, current, selected); err != nil {
			return err
		}
	} else if p.NextDefault != "" && (p.Request.Action == "default" || p.NextDefault != p.Current) {
		if _, err = tx.Exec(`INSERT INTO go_toolchain_default(id,version,previous) VALUES(1,?,?)
			ON CONFLICT(id) DO UPDATE SET version=excluded.version,
			previous=CASE WHEN go_toolchain_default.version=excluded.version
			THEN go_toolchain_default.previous ELSE go_toolchain_default.version END`, p.NextDefault, p.Current); err != nil {
			return err
		}
	}
	if _, err = tx.Exec("UPDATE go_toolchain_operations SET status='succeeded',completed_at=? WHERE id=? AND status='running'", time.Now().Unix(), op.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) revalidate(ctx context.Context, p Plan) error {
	if time.Now().Unix() >= p.ExpiresAt {
		return ErrChanged
	}
	next, err := m.review(ctx, p.Request)
	if err != nil {
		return err
	}
	if next.StateHash != p.StateHash || next.Candidate != p.Candidate || next.NextDefault != p.NextDefault || next.Requirements != p.Requirements ||
		(next.Release == nil) != (p.Release == nil) || next.Release != nil && *next.Release != *p.Release ||
		(next.removal == nil) != (p.removal == nil) || next.removal != nil && *next.removal != *p.removal {
		return ErrChanged
	}
	return nil
}

func checkBuilds(siteID int) error {
	var busy bool
	err := database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM deployments d JOIN sites s ON s.id=d.site_id
		WHERE s.app_type='laravel-go' AND (?=0 OR d.site_id=?) AND d.status IN ('pending','running'))`, siteID, siteID).Scan(&busy)
	if err != nil {
		return err
	}
	if busy {
		return ErrBusy
	}
	return nil
}

func admitHost(ctx context.Context) (func(), error) {
	short, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	lifecycle, err := packages.Lifecycle(short, false)
	if err != nil {
		return nil, errors.Join(ErrBusy, err)
	}
	packageLock, err := packages.Acquire(short)
	if err != nil {
		lifecycle()
		return nil, errors.Join(ErrBusy, err)
	}
	release := func() { packageLock(); lifecycle() }
	pending, err := database.PHPMaintenancePending()
	if err == nil && !pending {
		pending, err = scheduler.UpgradeBusy()
	}
	if err != nil || pending {
		release()
		if err != nil {
			return nil, err
		}
		return nil, ErrBusy
	}
	return release, nil
}

// DefaultAfter explains the new-site choice without changing an existing pin.
func (p Plan) DefaultAfter(source string) string {
	if p.Release != nil && (source == "managed" || source == "unconfigured") && version.Compare(p.Candidate, p.Current) > 0 {
		return p.Candidate
	}
	return p.Current
}
