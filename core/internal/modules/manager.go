package modules

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ModuleRecord struct {
	ID                  string              `json:"id"`
	Name                string              `json:"name"`
	Version             string              `json:"version"`
	Description         string              `json:"description"`
	Manifest            sdk.Manifest        `json:"manifest"`
	ApprovedPermissions sdk.Permissions     `json:"approved_permissions"`
	PendingPermissions  *sdk.PermissionDiff `json:"pending_permissions,omitempty"`
	Status              string              `json:"status"` // active | pending_approval | disabled
	Endpoint            string              `json:"endpoint"`
	Healthy             bool                `json:"healthy"`
	UpdatedAt           time.Time           `json:"updated_at"`
}

type Manager struct {
	db        *pgxpool.Pool
	masterKey []byte
	docker    *DockerClient
	mu        sync.RWMutex
	cache     map[string]*ModuleRecord
	http      *http.Client
}

func NewManager(db *pgxpool.Pool, masterKey []byte, dockerSock string) *Manager {
	return &Manager{
		db:        db,
		masterKey: masterKey,
		docker:    NewDockerClient(dockerSock),
		cache:     make(map[string]*ModuleRecord),
		http:      &http.Client{Timeout: 3 * time.Second},
	}
}

func (m *Manager) DockerAvailable() bool {
	return m.docker.Available()
}

// DiscoverLocalManifests scans modules/*/module.yaml on startup and registers/updates them.
func (m *Manager) DiscoverLocalManifests(ctx context.Context, modulesDir string, endpoints map[string]string) error {
	entries, err := os.ReadDir(modulesDir)
	if err != nil {
		return nil // optional in container deployments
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
		endpoint := parsed.Runtime.Endpoint
		if override := endpoints[parsed.ID]; override != "" {
			endpoint = override
		}
		if endpoint == "" {
			endpoint = fmt.Sprintf("http://localhost:%d", parsed.Runtime.Port)
		}
		autoApprove := strings.HasPrefix(parsed.ID, "core.")
		if _, err := m.RegisterManifest(ctx, raw, endpoint, autoApprove); err != nil {
			log.Printf("WARN: register module %s: %v", parsed.ID, err)
		}
	}
	return m.ReloadCache(ctx)
}

func (m *Manager) RegisterManifest(ctx context.Context, rawYAML []byte, endpoint string, autoApproveFirstParty bool) (*ModuleRecord, error) {
	parsed, err := sdk.ParseManifest(rawYAML)
	if err != nil {
		return nil, err
	}
	if endpoint == "" {
		endpoint = parsed.Runtime.Endpoint
	}
	if endpoint == "" {
		endpoint = fmt.Sprintf("http://localhost:%d", parsed.Runtime.Port)
	}

	var existingApprovedRaw []byte
	var existingStatus string
	err = m.db.QueryRow(ctx,
		`SELECT approved_permissions, status FROM modules WHERE id = $1`, parsed.ID,
	).Scan(&existingApprovedRaw, &existingStatus)

	var approved sdk.Permissions
	var pending *sdk.PermissionDiff
	status := "pending_approval"

	if err != nil {
		// Brand-new module.
		if autoApproveFirstParty {
			approved = parsed.Permissions
			status = "active"
		} else {
			diff := sdk.DiffPermissions(sdk.Permissions{}, parsed.Permissions)
			pending = &diff
		}
	} else {
		_ = json.Unmarshal(existingApprovedRaw, &approved)
		diff := sdk.DiffPermissions(approved, parsed.Permissions)
		if diff.RequiresApproval() {
			if autoApproveFirstParty {
				approved = parsed.Permissions
				status = "active"
			} else {
				pending = &diff
				status = "pending_approval"
			}
		} else {
			status = existingStatus
			if status == "" {
				status = "active"
			}
		}
	}

	approvedJSON, _ := json.Marshal(approved)
	var pendingJSON []byte
	if pending != nil {
		pendingJSON, _ = json.Marshal(pending)
	}

	_, err = m.db.Exec(ctx, `
		INSERT INTO modules (id, name, version, description, manifest_yaml, approved_permissions, pending_permissions, status, endpoint, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOW())
		ON CONFLICT (id) DO UPDATE SET
			name = EXCLUDED.name,
			version = EXCLUDED.version,
			description = EXCLUDED.description,
			manifest_yaml = EXCLUDED.manifest_yaml,
			approved_permissions = EXCLUDED.approved_permissions,
			pending_permissions = EXCLUDED.pending_permissions,
			status = EXCLUDED.status,
			endpoint = EXCLUDED.endpoint,
			updated_at = NOW()
	`, parsed.ID, parsed.Name, parsed.Version, parsed.Description, string(rawYAML), approvedJSON, pendingJSON, status, endpoint)
	if err != nil {
		return nil, err
	}
	_ = m.ReloadCache(ctx)
	return m.Get(parsed.ID), nil
}

func (m *Manager) ApproveModule(ctx context.Context, id string) (*ModuleRecord, error) {
	rec := m.Get(id)
	if rec == nil {
		return nil, fmt.Errorf("module %s not found", id)
	}
	approvedJSON, _ := json.Marshal(rec.Manifest.Permissions)
	_, err := m.db.Exec(ctx,
		`UPDATE modules SET approved_permissions = $1, pending_permissions = NULL, status = 'active', updated_at = NOW() WHERE id = $2`,
		approvedJSON, id,
	)
	if err != nil {
		return nil, err
	}
	_ = m.ReloadCache(ctx)
	return m.Get(id), nil
}

func (m *Manager) ReloadCache(ctx context.Context) error {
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
		if parsed, err := sdk.ParseManifest([]byte(rawYAML)); err == nil {
			rec.Manifest = *parsed
		}
		_ = json.Unmarshal(approvedRaw, &rec.ApprovedPermissions)
		if len(pendingRaw) > 0 {
			var diff sdk.PermissionDiff
			if json.Unmarshal(pendingRaw, &diff) == nil && diff.RequiresApproval() {
				rec.PendingPermissions = &diff
			}
		}
		next[rec.ID] = &rec
	}
	m.mu.Lock()
	m.cache = next
	m.mu.Unlock()
	return nil
}

func (m *Manager) List(ctx context.Context) []*ModuleRecord {
	m.mu.RLock()
	items := make([]*ModuleRecord, 0, len(m.cache))
	for _, v := range m.cache {
		cp := *v
		items = append(items, &cp)
	}
	m.mu.RUnlock()

	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	var wg sync.WaitGroup
	for _, rec := range items {
		wg.Go(func() { rec.Healthy = m.checkHealth(ctx, rec) })
	}
	wg.Wait()
	return items
}

func (m *Manager) Get(id string) *ModuleRecord {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if rec, ok := m.cache[id]; ok {
		cp := *rec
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(rec.Endpoint, "/")+hp, nil)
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

func (m *Manager) IssueTokenFor(rec *ModuleRecord) (string, error) {
	return sdk.IssueModuleToken(m.masterKey, sdk.ModuleClaims{
		ModuleID:  rec.ID,
		API:       rec.ApprovedPermissions.API,
		Subscribe: rec.ApprovedPermissions.Events.Subscribe,
		Publish:   rec.ApprovedPermissions.Events.Publish,
		ExpiresAt: time.Now().Add(15 * time.Minute).Unix(),
	})
}

// ProxyHandler forwards /m/{moduleID}/... to the module with a scoped capability token.
func (m *Manager) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		trimmed := strings.TrimPrefix(r.URL.Path, "/m/")
		parts := strings.SplitN(trimmed, "/", 2)
		if len(parts) == 0 || parts[0] == "" {
			http.Error(w, `{"error":"missing module id"}`, http.StatusBadRequest)
			return
		}
		moduleID := parts[0]
		subPath := "/"
		if len(parts) == 2 {
			subPath = "/" + parts[1]
		}

		rec := m.Get(moduleID)
		if rec == nil {
			http.Error(w, `{"error":"module not found"}`, http.StatusNotFound)
			return
		}
		if rec.Status != "active" {
			http.Error(w, `{"error":"module pending permission approval or disabled"}`, http.StatusForbidden)
			return
		}
		target, err := url.Parse(rec.Endpoint)
		if err != nil {
			http.Error(w, `{"error":"invalid module endpoint"}`, http.StatusBadGateway)
			return
		}
		tok, err := m.IssueTokenFor(rec)
		if err != nil {
			http.Error(w, `{"error":"failed to mint module token"}`, http.StatusInternalServerError)
			return
		}

		proxy := httputil.NewSingleHostReverseProxy(target)
		origDirector := proxy.Director
		proxy.Director = func(req *http.Request) {
			origDirector(req)
			req.URL.Path = subPath
			req.Host = target.Host
			req.Header.Set(sdk.HeaderModuleToken, tok)
			if u := auth.UserFromContext(r.Context()); u != nil {
				req.Header.Set(sdk.HeaderUserID, u.ID)
				req.Header.Set(sdk.HeaderUserRole, u.Role)
			}
		}
		proxy.ErrorHandler = func(w http.ResponseWriter, req *http.Request, err error) {
			http.Error(w, fmt.Sprintf(`{"error":"module %s unreachable: %v"}`, moduleID, err), http.StatusBadGateway)
		}
		proxy.ServeHTTP(w, r)
	})
}
