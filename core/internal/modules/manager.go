package modules

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/homecore/homecore/core/internal/version"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ModuleRecord struct {
	ID                       string              `json:"id"`
	Name                     string              `json:"name"`
	Version                  string              `json:"version"`
	InstalledVersion         string              `json:"installed_version,omitempty"`
	CoreCompatibility        string              `json:"core_compatibility,omitempty"`
	CoreCompatibilityMessage string              `json:"core_compatibility_message,omitempty"`
	Description              string              `json:"description"`
	ManifestSHA256           string              `json:"manifest_sha256"`
	Manifest                 sdk.Manifest        `json:"manifest"`
	ApprovedPermissions      sdk.Permissions     `json:"approved_permissions"`
	PendingPermissions       *sdk.PermissionDiff `json:"pending_permissions,omitempty"`
	Status                   string              `json:"status"` // available | active | pending_approval | disabled
	Endpoint                 string              `json:"endpoint"`
	Healthy                  bool                `json:"healthy"`
	Container                *ContainerSummary   `json:"container,omitempty"`
	UpdatedAt                time.Time           `json:"updated_at"`
}

type RuntimeOptions struct {
	DatabaseURL        string
	MasterKeyHex       string
	InternalSecret     string
	DockerNetwork      string
	DataHostDir        string
	ModuleRegistry     string
	ModuleTag          string
	CoreInternalURL    string
	NATSInternalURL    string
	DefaultOllamaURL   string
	DefaultOllamaModel string
	TailscaleAuthKey   string
}

type Manager struct {
	db          *pgxpool.Pool
	privKey     ed25519.PrivateKey
	docker      *DockerClient
	opts        RuntimeOptions
	coreVersion string
	mu          sync.RWMutex
	cache          map[string]*ModuleRecord
	http           *http.Client
	proxyTransport http.RoundTripper
	reloadMu       sync.Mutex
	updateMu    sync.RWMutex
	lastReport  *UpdateCheckReport
	autoCheck   *bool
}

func NewManager(db *pgxpool.Pool, privKey ed25519.PrivateKey, dockerSock string) *Manager {
	return &Manager{
		db:      db,
		privKey: privKey,
		docker:  NewDockerClient(dockerSock),
		cache:   make(map[string]*ModuleRecord),
		http: &http.Client{
			Timeout:       3 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DialContext:           (&net.Dialer{Timeout: 3 * time.Second}).DialContext,
				TLSHandshakeTimeout:   5 * time.Second,
				ResponseHeaderTimeout: 5 * time.Second,
				IdleConnTimeout:       90 * time.Second,
			},
		},
		proxyTransport: &http.Transport{
			DialContext:           (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
			TLSHandshakeTimeout:   5 * time.Second,
			ResponseHeaderTimeout: 3 * time.Minute,
			IdleConnTimeout:       90 * time.Second,
		},
	}
}

func (m *Manager) DockerAvailable() bool {
	return m.docker.Available()
}

func (m *Manager) DockerError() string {
	return m.docker.Error()
}

func (m *Manager) SetRuntimeOptions(opts RuntimeOptions) {
	m.mu.Lock()
	m.opts = opts
	m.mu.Unlock()
}

// DiscoverLocalManifests scans modules/*/module.yaml on startup and registers/updates them.
func (m *Manager) DiscoverLocalManifests(ctx context.Context, modulesDir string, endpoints map[string]string) error {
	entries, err := os.ReadDir(modulesDir)
	if os.IsNotExist(err) {
		return m.ReloadCache(ctx)
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		manifestPath := filepath.Join(modulesDir, entry.Name(), "module.yaml")
		raw, err := os.ReadFile(manifestPath)
		if err != nil {
			continue
		}
		parsed, err := sdk.ParseManifest(raw)
		if err != nil {
			log.Printf("WARN: invalid manifest at %s: %v", manifestPath, err)
			continue
		}
		if _, err := m.RegisterManifest(ctx, raw, endpoints[parsed.ID], true); err != nil {
			log.Printf("WARN: register module %s: %v", parsed.ID, err)
		}
	}
	return m.ReloadCache(ctx)
}

var (
	ErrInvalid  = errors.New("invalid module")
	ErrNotFound = errors.New("module not found")
	ErrChanged  = errors.New("module manifest changed")
)

// Bind out-of-band endpoint overrides to the same approval as the YAML.
func manifestDigest(raw, endpoint string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(raw+"\x00"+endpoint)))
}

func runtimeRequiresApproval(old, next sdk.RuntimeConfig, builtin bool) bool {
	if old == next {
		return false
	}
	if !builtin {
		return true
	}
	// Built-in core.* upgrades that only change the image tag on the same repository
	// keep the module active so the operator can check/apply updates without lockout.
	oldRepo, _, err1 := splitImageRef(old.Image)
	nextRepo, _, err2 := splitImageRef(next.Image)
	if err1 != nil || err2 != nil || oldRepo != nextRepo {
		return true
	}
	oldCmp := old
	nextCmp := next
	oldCmp.Image = oldRepo
	nextCmp.Image = nextRepo
	return oldCmp != nextCmp
}

func endpointFor(parsed *sdk.Manifest, override string, local bool) (string, error) {
	if !local && strings.HasPrefix(parsed.ID, "core.") {
		return "", fmt.Errorf("%w: reserved namespace", ErrInvalid)
	}
	endpoint := override
	if endpoint == "" {
		endpoint = parsed.Runtime.Endpoint
	}
	if local && endpoint == "" {
		endpoint = fmt.Sprintf("http://localhost:%d", parsed.Runtime.Port)
	}
	for _, value := range []string{endpoint, parsed.Runtime.Endpoint} {
		if value == "" && endpoint != "" {
			continue
		}
		u, err := url.Parse(value)
		if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.Fragment != "" {
			return "", fmt.Errorf("%w: invalid HTTP endpoint", ErrInvalid)
		}
	}
	return endpoint, nil
}

func (m *Manager) RegisterManifest(ctx context.Context, rawYAML []byte, override string, local bool) (*ModuleRecord, error) {
	parsed, err := sdk.ParseManifest(rawYAML)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	endpoint, err := endpointFor(parsed, override, local)
	if err != nil {
		return nil, err
	}
	err = pgx.BeginFunc(ctx, m.db, func(tx pgx.Tx) error {
		// Insert first so racing initial registrations also serialize on the same row.
		tag, err := tx.Exec(ctx, `INSERT INTO modules (id, name, version, manifest_yaml, endpoint)
            VALUES ($1, $2, $3, $4, $5) ON CONFLICT (id) DO NOTHING`, parsed.ID, parsed.Name, parsed.Version, string(rawYAML), endpoint)
		if err != nil {
			return err
		}
		var oldRaw, oldEndpoint, status string
		var approved sdk.Permissions
		err = tx.QueryRow(ctx, `SELECT manifest_yaml, endpoint, status, approved_permissions
            FROM modules WHERE id = $1 FOR UPDATE`, parsed.ID).Scan(&oldRaw, &oldEndpoint, &status, &approved)
		if err != nil {
			return err
		}
		old, err := sdk.ParseManifest([]byte(oldRaw))
		if err != nil {
			return err
		}
		diff := sdk.DiffPermissions(approved, parsed.Permissions)
		switch {
		case status == "available" && local && strings.HasPrefix(parsed.ID, "core."):
			// Keep catalog entries installable across restarts and manifest changes.
		case oldEndpoint != endpoint || runtimeRequiresApproval(old.Runtime, parsed.Runtime, local && strings.HasPrefix(parsed.ID, "core.")):
			status = "pending_approval"
		case local && strings.HasPrefix(parsed.ID, "core.") && tag.RowsAffected() == 1:
			status = m.initialBuiltinStatus(ctx, parsed, endpoint)
		case diff.RequiresApproval():
			status = "pending_approval"
		}
		var pending *sdk.PermissionDiff
		if status == "active" {
			approved = parsed.Permissions
		} else if status == "pending_approval" && diff.RequiresApproval() {
			pending = &diff
		}
		_, err = tx.Exec(ctx, `UPDATE modules SET
            name = $2, version = $3, description = $4, manifest_yaml = $5,
            approved_permissions = $6, pending_permissions = $7, status = $8,
            endpoint = $9, updated_at = NOW() WHERE id = $1`, parsed.ID, parsed.Name, parsed.Version, parsed.Description, string(rawYAML), approved, pending, status, endpoint)
		return err
	})
	if err != nil {
		return nil, err
	}
	return m.refresh(ctx, parsed.ID)
}

func (m *Manager) ApproveModule(ctx context.Context, id string, expected *string) (*ModuleRecord, error) {
	return m.activateModule(ctx, id, expected, "")
}

func (m *Manager) activateModule(ctx context.Context, id string, expected *string, installedEndpoint string) (*ModuleRecord, error) {
	err := pgx.BeginFunc(ctx, m.db, func(tx pgx.Tx) error {
		var raw, endpoint string
		err := tx.QueryRow(ctx, `SELECT manifest_yaml,endpoint FROM modules WHERE id=$1 FOR UPDATE`, id).Scan(&raw, &endpoint)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if expected != nil && *expected != manifestDigest(raw, endpoint) {
			return ErrChanged
		}
		parsed, err := sdk.ParseManifest([]byte(raw))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE modules SET approved_permissions = $1, pending_permissions = NULL,
            status = 'active', endpoint=COALESCE(NULLIF($3,''),endpoint), updated_at = NOW() WHERE id = $2`, parsed.Permissions, id, installedEndpoint)
		return err
	})
	if err != nil {
		return nil, err
	}
	return m.refresh(ctx, id)
}

func (m *Manager) refresh(ctx context.Context, id string) (*ModuleRecord, error) {
	// A client disconnect after commit must not leave the old endpoint authorized.
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := m.ReloadCache(work); err != nil {
		m.mu.Lock()
		delete(m.cache, id)
		m.mu.Unlock()
		return nil, err
	}
	return m.Get(id), nil
}

func (m *Manager) ReloadCache(ctx context.Context) error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	rows, err := m.db.Query(ctx, `
		SELECT id, name, version, description, manifest_yaml, approved_permissions, pending_permissions, status, endpoint, updated_at
		FROM modules ORDER BY id ASC
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	next := make(map[string]*ModuleRecord)
	for rows.Next() {
		var rec ModuleRecord
		var rawYAML string
		var approvedRaw, pendingRaw []byte
		if err := rows.Scan(&rec.ID, &rec.Name, &rec.Version, &rec.Description, &rawYAML, &approvedRaw, &pendingRaw, &rec.Status, &rec.Endpoint, &rec.UpdatedAt); err != nil {
			return err
		}
		parsed, err := sdk.ParseManifest([]byte(rawYAML))
		if err != nil {
			return err
		}
		rec.Manifest = *parsed
		rec.ManifestSHA256 = manifestDigest(rawYAML, rec.Endpoint)
		if err := json.Unmarshal(approvedRaw, &rec.ApprovedPermissions); err != nil {
			return err
		}
		if len(pendingRaw) > 0 {
			var diff sdk.PermissionDiff
			if json.Unmarshal(pendingRaw, &diff) == nil && diff.RequiresApproval() {
				rec.PendingPermissions = &diff
			}
		}
		next[rec.ID] = &rec
	}
	if err := rows.Err(); err != nil {
		return err
	}
	m.mu.Lock()
	for id, rec := range next {
		if prev := m.cache[id]; prev != nil && prev.ManifestSHA256 == rec.ManifestSHA256 && prev.Status == rec.Status {
			rec.Healthy = prev.Healthy
			rec.Container = prev.Container
		}
	}
	m.cache = next
	m.mu.Unlock()
	return nil
}

func (m *Manager) CoreVersion() string {
	if strings.TrimSpace(m.coreVersion) != "" {
		return strings.TrimSpace(m.coreVersion)
	}
	return version.AppVersion
}

func versionFromImageTag(image string) string {
	_, tag, err := splitImageRef(image)
	if err != nil {
		return ""
	}
	v := cleanVersionLabel(tag)
	if v == "" || strings.HasPrefix(v, "sha256:") {
		return ""
	}
	if _, err := sdk.CheckCoreVersion(v, ">=0.0.0"); err != nil {
		return ""
	}
	return v
}

func (m *Manager) enrichRecord(rec *ModuleRecord) {
	if rec == nil {
		return
	}
	if rec.Container != nil {
		if rec.Container.Version != "" {
			rec.InstalledVersion = rec.Container.Version
		} else if v := versionFromImageTag(rec.Container.Image); v != "" {
			rec.InstalledVersion = v
		}
	}
	coreVer := m.CoreVersion()
	rec.CoreCompatibility = string(sdk.CoreCompatOK)
	rec.CoreCompatibilityMessage = ""

	if rec.Container != nil && strings.TrimSpace(rec.Container.CoreVersion) != "" {
		if status, err := sdk.CheckCoreVersion(coreVer, rec.Container.CoreVersion); err == nil && status != sdk.CoreCompatOK {
			rec.CoreCompatibility = string(status)
			if status == sdk.CoreCompatTooHigh {
				rec.CoreCompatibilityMessage = fmt.Sprintf("Installed module supports Core %s (running v%s). Force update required.", rec.Container.CoreVersion, coreVer)
			} else {
				rec.CoreCompatibilityMessage = fmt.Sprintf("Installed module requires Core %s (running v%s). Update Core.", rec.Container.CoreVersion, coreVer)
			}
			return
		}
	}
	if req := strings.TrimSpace(rec.Manifest.Dependencies.CoreVersion); req != "" {
		if status, err := sdk.CheckCoreVersion(coreVer, req); err == nil && status != sdk.CoreCompatOK {
			rec.CoreCompatibility = string(status)
			if status == sdk.CoreCompatTooLow {
				if rec.Container != nil {
					rec.CoreCompatibilityMessage = fmt.Sprintf("Update requires Core %s (running v%s). Update Core before updating this module.", req, coreVer)
				} else {
					rec.CoreCompatibilityMessage = fmt.Sprintf("Requires Core %s (running v%s). Update Core before installing.", req, coreVer)
				}
			} else {
				rec.CoreCompatibilityMessage = fmt.Sprintf("Module targets Core %s (running v%s).", req, coreVer)
			}
		}
	}
}

func (m *Manager) List(ctx context.Context) []*ModuleRecord {
	m.mu.RLock()
	items := make([]*ModuleRecord, 0, len(m.cache))
	for _, v := range m.cache {
		cp := *v
		if v.Container != nil {
			cc := *v.Container
			cp.Container = &cc
		}
		m.enrichRecord(&cp)
		items = append(items, &cp)
	}
	m.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	return items
}

func (m *Manager) PollHealth(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		m.pollOnce(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) pollOnce(ctx context.Context) {
	managed := map[string]*ContainerSummary{}
	if m.docker.Available() {
		if list, err := m.docker.ListManaged(ctx); err == nil {
			for i := range list {
				if id := list[i].Labels[labelModuleID]; id != "" {
					managed[id] = list[i].Summary()
				}
			}
		}
	}

	var wg sync.WaitGroup
	for _, rec := range m.List(ctx) {
		wg.Go(func() {
			healthy := m.checkHealth(ctx, rec)
			m.mu.Lock()
			defer m.mu.Unlock()
			if current := m.cache[rec.ID]; current != nil && current.UpdatedAt.Equal(rec.UpdatedAt) {
				current.Healthy = healthy
				if m.docker.Available() {
					current.Container = managed[rec.ID]
				}
			}
		})
	}
	wg.Wait()
}

func (m *Manager) Get(id string) *ModuleRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec, ok := m.cache[id]; ok {
		cp := *rec
		if rec.Container != nil {
			cc := *rec.Container
			cp.Container = &cc
		}
		m.enrichRecord(&cp)
		return &cp
	}
	return nil
}

func (m *Manager) checkHealth(ctx context.Context, rec *ModuleRecord) bool {
	if rec.Endpoint == "" || rec.Status != "active" {
		return false
	}
	hp := rec.Manifest.Runtime.HealthPath
	if hp == "" {
		hp = "/healthz"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(rec.Endpoint, "/")+"/"+strings.TrimLeft(hp, "/"), nil)
	if err != nil {
		return false
	}
	resp, err := m.http.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode >= 200 && resp.StatusCode < 300
}

func (m *Manager) initialBuiltinStatus(ctx context.Context, manifest *sdk.Manifest, endpoint string) string {
	if !m.docker.Available() {
		return "active"
	}
	probe, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	c, _ := m.docker.FindModuleContainer(probe, manifest.ID)
	if c != nil && c.State == "running" {
		return "active"
	}
	if m.checkHealth(probe, &ModuleRecord{Manifest: *manifest, Endpoint: endpoint, Status: "active"}) {
		return "active"
	}
	return "available"
}
