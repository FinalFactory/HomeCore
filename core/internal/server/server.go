package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/assistant"
	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/bus"
	"github.com/homecore/homecore/core/internal/config"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/skins"
	"github.com/homecore/homecore/core/internal/vault"
	"github.com/homecore/homecore/core/internal/ws"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	assistant  *assistant.Service
	cfg        config.Config
	logins     loginLimiter
	challenges *auth.ChallengeStore
	db         *pgxpool.Pool
	vault      *vault.Vault
	bus        *bus.Bus
	authSvc    *auth.Service
	skinMgr    *skins.Manager
	modMgr     *modules.Manager
	wsHub      *ws.Hub
	httpCli    *http.Client
	started    time.Time
}

func New(cfg config.Config, pool *pgxpool.Pool, v *vault.Vault, b *bus.Bus, modMgr *modules.Manager) *Server {
	authSvc := auth.NewService(pool)
	return &Server{
		cfg:        cfg,
		assistant:  assistant.New(pool, v, modMgr, b.Conn),
		started:    time.Now(),
		challenges: auth.NewChallengeStore(),
		db:         pool,
		vault:      v,
		bus:        b,
		authSvc:    authSvc,
		skinMgr:    skins.New(pool),
		modMgr:     modMgr,
		wsHub:      ws.NewHub(authSvc, b.Conn, cfg.AllowOrigin),
		httpCli:    &http.Client{Timeout: 4 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
	}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Public endpoints
	mux.HandleFunc("GET /api/healthz", s.handleHealth)
	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/setup", s.handleAuthSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.HandleFunc("POST /api/auth/pair/exchange", s.handlePairExchange)
	mux.HandleFunc("POST /api/auth/passkey/setup/begin", s.handlePasskeySetupBegin)
	mux.HandleFunc("POST /api/auth/passkey/setup/finish", s.handlePasskeySetupFinish)
	mux.HandleFunc("POST /api/auth/passkey/login/begin", s.handlePasskeyLoginBegin)
	mux.HandleFunc("POST /api/auth/passkey/login/finish", s.handlePasskeyLoginFinish)
	mux.HandleFunc("POST /api/auth/recovery/begin", s.handleRecoveryBegin)
	mux.HandleFunc("POST /api/auth/recovery/finish", s.handleRecoveryFinish)

	mux.HandleFunc("GET /api/auth/module-pubkey", s.handlePublicKey)
	mux.HandleFunc("POST /api/internal/service-token", s.handleServiceToken)

	// WebSocket (session cookie or Bearer header)
	mux.Handle("/api/ws", s.wsHub)

	// Authenticated Core API
	authed := http.NewServeMux()
	s.assistantRoutes(authed)
	authed.HandleFunc("GET /api/auth/me", s.handleMe)
	authed.HandleFunc("GET /api/auth/passkeys", s.handleListPasskeys)
	authed.HandleFunc("POST /api/auth/passkeys/register/begin", s.handleAddPasskeyBegin)
	authed.HandleFunc("POST /api/auth/passkeys/register/finish", s.handleAddPasskeyFinish)
	authed.HandleFunc("DELETE /api/auth/passkeys/{id}", s.handleDeletePasskey)
	authed.HandleFunc("PUT /api/auth/password", s.handleSetPassword)
	authed.HandleFunc("POST /api/auth/pair/create", s.handlePairCreate)
	authed.HandleFunc("GET /api/auth/sessions", s.handleListSessions)
	authed.HandleFunc("DELETE /api/auth/sessions/{id}", s.handleRevokeSession)
	authed.HandleFunc("GET /api/users", admin(s.handleListUsers))
	authed.HandleFunc("POST /api/users", admin(s.handleCreateUser))
	authed.HandleFunc("DELETE /api/users/{id}", admin(s.handleDeleteUser))
	authed.HandleFunc("GET /api/dashboard/widgets", s.handleDashboardWidgets)
	authed.HandleFunc("GET /api/ui/manifest", s.handleUIManifest)
	authed.HandleFunc("GET /api/skins", s.handleSkins)
	authed.HandleFunc("POST /api/skins", admin(s.handleInstallSkin))
	authed.HandleFunc("PUT /api/skins/active", s.handleActiveSkin)
	authed.HandleFunc("GET /api/modules", s.handleListModules)
	authed.HandleFunc("GET /api/modules/updates", admin(s.handleGetModuleUpdates))
	authed.HandleFunc("PUT /api/modules/updates/settings", admin(s.handleUpdateModuleSettings))
	authed.HandleFunc("POST /api/modules/register", admin(s.handleRegisterModule))
	authed.HandleFunc("POST /api/modules/check-updates", admin(s.handleCheckModuleUpdates))
	authed.HandleFunc("POST /api/modules/update-all", admin(s.handleUpdateAllModules))
	authed.HandleFunc("POST /api/modules/{id}/approve", admin(s.handleApproveModule))
	authed.HandleFunc("POST /api/modules/{id}/install", admin(s.handleInstallModule))
	authed.HandleFunc("POST /api/modules/{id}/start", admin(s.handleStartModule))
	authed.HandleFunc("POST /api/modules/{id}/stop", admin(s.handleStopModule))
	authed.HandleFunc("POST /api/modules/{id}/restart", admin(s.handleRestartModule))
	authed.HandleFunc("POST /api/modules/{id}/update", admin(s.handleUpdateModule))
	authed.HandleFunc("DELETE /api/modules/{id}/container", admin(s.handleUninstallModule))
	authed.HandleFunc("GET /api/modules/{id}/config", admin(s.handleGetModuleConfig))
	authed.HandleFunc("PUT /api/modules/{id}/config", admin(s.handleUpdateModuleConfig))
	authed.HandleFunc("GET /api/modules/{id}/logs", admin(s.handleModuleLogs))
	authed.HandleFunc("GET /api/approvals", s.handleListApprovals)
	authed.HandleFunc("POST /api/approvals/{id}/resolve", admin(s.handleResolveApproval))
	authed.HandleFunc("GET /api/search", s.handleGlobalSearch)

	mux.Handle("/api/", s.authSvc.RequireAuth(authed))
	mux.Handle("/m/", s.authSvc.RequireAuth(s.modMgr.ProxyHandler()))

	// Static React/Vite SPA fallback
	mux.Handle("/", s.spaHandler())

	return s.protect(mux)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.buildInfo(map[string]any{
		"status":           "ok",
		"service":          "homecore-core",
		"docker_available": s.modMgr.DockerAvailable(),
	}))
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	needsSetup, err := s.authSvc.NeedsSetup(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	u, _ := s.authSvc.ResolveToken(r.Context(), auth.ExtractToken(r))
	hasPasskeys, _ := s.authSvc.HasAnyPasskeys(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"needs_setup":   needsSetup,
		"authenticated": u != nil,
		"has_passkeys":  hasPasskeys,
		"user":          u,
	})
}

func (s *Server) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	tok, u, err := s.authSvc.Setup(r.Context(), req.Username, req.DisplayName, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrSetupComplete):
			writeErr(w, 409, err.Error())
		case errors.Is(err, auth.ErrInvalidUser):
			writeErr(w, 400, err.Error())
		default:
			internalError(w, err)
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		DeviceName string `json:"device_name"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if !s.logins.allow(r.RemoteAddr, req.Username) {
		w.Header().Set("Retry-After", "60")
		writeErr(w, 429, "too many login attempts")
		return
	}
	tok, u, err := s.authSvc.Authenticate(r.Context(), req.Username, req.Password, req.DeviceName)
	if err != nil {
		if errors.Is(err, auth.ErrCredentials) {
			writeErr(w, 401, "invalid credentials")
		} else {
			internalError(w, err)
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if err := s.authSvc.RevokeToken(r.Context(), auth.ExtractToken(r)); err != nil {
		internalError(w, err)
		return
	}
	auth.ClearSessionCookie(w)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"user": auth.UserFromContext(r.Context())})
}

// handleUIManifest drives both the Web sidebar and Android Companion App dynamic drawer.
func (s *Server) handleUIManifest(w http.ResponseWriter, r *http.Request) {
	mods := s.modMgr.List(r.Context())
	type navEntry struct {
		ModuleID   string `json:"module_id"`
		Label      string `json:"label"`
		Icon       string `json:"icon"`
		Path       string `json:"path"`
		MobileMode string `json:"mobile_mode"`
		Healthy    bool   `json:"healthy"`
	}
	type settingsSection struct {
		ModuleID string `json:"module_id"`
		Label    string `json:"label"`
		Icon     string `json:"icon"`
		Path     string `json:"path"`
		Healthy  bool   `json:"healthy"`
	}
	sections := make([]settingsSection, 0)
	nav := make([]navEntry, 0)
	for _, m := range mods {
		if !s.showModule(m, false) {
			continue
		}
		if path := m.Manifest.UI.SettingsPath; path != "" {
			icon := "settings"
			if items := m.Manifest.UI.NavItems; len(items) > 0 {
				icon = items[0].Icon
			}
			sections = append(sections, settingsSection{ModuleID: m.ID, Label: m.Name, Icon: icon, Path: "/m/" + m.ID + "/" + strings.TrimLeft(path, "/"), Healthy: m.Healthy})
		}
		for _, item := range m.Manifest.UI.NavItems {
			mode := item.MobileMode
			if mode == "" {
				mode = "webview"
			}
			nav = append(nav, navEntry{
				ModuleID:   m.ID,
				Label:      item.Label,
				Icon:       item.Icon,
				Path:       item.Path,
				MobileMode: mode,
				Healthy:    m.Healthy,
			})
		}
	}
	s.writeActive(w, r, s.buildInfo(map[string]any{
		"app_name":          "HomeCore",
		"docker_available":  s.modMgr.DockerAvailable(),
		"docker_error":      s.modMgr.DockerError(),
		"nav":               nav,
		"settings_sections": sections,
		"modules":           mods,
	}))
}

func (s *Server) handleListModules(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"docker_available": s.modMgr.DockerAvailable(),
		"docker_error":     s.modMgr.DockerError(),
		"modules":          s.modMgr.List(r.Context()),
	})
}

func (s *Server) handleRegisterModule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ManifestYAML string `json:"manifest_yaml"`
		Endpoint     string `json:"endpoint"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	rec, err := s.modMgr.RegisterManifest(r.Context(), []byte(req.ManifestYAML), req.Endpoint, false)
	if err != nil {
		if errors.Is(err, modules.ErrInvalid) {
			writeErr(w, 400, err.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, rec)
}

func (s *Server) handleApproveModule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		ManifestSHA256 json.RawMessage `json:"manifest_sha256"`
	}
	if r.ContentLength != 0 {
		if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, 400, "invalid json")
			return
		}
	}
	var expected *string
	if req.ManifestSHA256 != nil {
		if json.Unmarshal(req.ManifestSHA256, &expected) != nil || expected == nil {
			writeErr(w, 400, "invalid manifest_sha256")
			return
		}
	}
	rec, err := s.modMgr.ApproveModule(r.Context(), id, expected)
	if err != nil {
		switch {
		case errors.Is(err, modules.ErrNotFound):
			writeErr(w, 404, err.Error())
		case errors.Is(err, modules.ErrChanged):
			writeErr(w, 409, err.Error())
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func writeModuleLifecycleErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, modules.ErrNotFound):
		writeErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, modules.ErrRetentionProtected), errors.Is(err, modules.ErrChanged), errors.Is(err, modules.ErrCoreIncompatible):
		writeErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, modules.ErrDockerUnavailable):
		writeErr(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, modules.ErrInvalid), errors.Is(err, modules.ErrNotContainer), errors.Is(err, modules.ErrNotInstalled):
		writeErr(w, http.StatusBadRequest, err.Error())
	default:
		internalError(w, err)
	}
}

func (s *Server) handleInstallModule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req modules.InstallOptions
	if r.ContentLength != 0 {
		if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	rec, err := s.modMgr.InstallModule(r.Context(), id, req)
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleStartModule(w http.ResponseWriter, r *http.Request) {
	rec, err := s.modMgr.StartModule(r.Context(), r.PathValue("id"))
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleStopModule(w http.ResponseWriter, r *http.Request) {
	rec, err := s.modMgr.StopModule(r.Context(), r.PathValue("id"))
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleRestartModule(w http.ResponseWriter, r *http.Request) {
	rec, err := s.modMgr.RestartModule(r.Context(), r.PathValue("id"))
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleUpdateModule(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Image string `json:"image"`
	}
	if r.ContentLength != 0 {
		if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	rec, err := s.modMgr.UpdateModule(r.Context(), r.PathValue("id"), req.Image)
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleGetModuleUpdates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, s.modMgr.GetUpdateSettings(r.Context()))
}

func (s *Server) handleUpdateModuleSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AutoCheckEnabled *bool `json:"auto_check_enabled"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil || req.AutoCheckEnabled == nil {
		writeErr(w, http.StatusBadRequest, "auto_check_enabled boolean is required")
		return
	}
	if err := s.modMgr.SetAutoUpdateCheck(r.Context(), *req.AutoCheckEnabled); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.modMgr.GetUpdateSettings(r.Context()))
}

func (s *Server) handleCheckModuleUpdates(w http.ResponseWriter, r *http.Request) {
	report, err := s.modMgr.CheckModuleUpdates(r.Context())
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}

func (s *Server) handleUpdateAllModules(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ModuleIDs []string `json:"module_ids"`
		Force     bool     `json:"force"`
	}
	if r.ContentLength != 0 {
		if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "invalid json")
			return
		}
	}
	results, err := s.modMgr.UpdateAllModules(r.Context(), req.ModuleIDs, req.Force)
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	updatedCount := 0
	failedCount := 0
	for _, res := range results {
		if res.Updated {
			updatedCount++
		} else if res.Error != "" {
			failedCount++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"updated": updatedCount,
		"failed":  failedCount,
		"results": results,
	})
}

func (s *Server) handleUninstallModule(w http.ResponseWriter, r *http.Request) {
	purge := r.URL.Query().Get("purge_data") == "true"
	confirm := r.Header.Get("X-HomeCore-Accounting-Purge-Confirm")
	if confirm == "" {
		confirm = r.URL.Query().Get("z3_export_sha256")
	}
	rec, err := s.modMgr.UninstallModuleWithConfirm(r.Context(), r.PathValue("id"), purge, confirm)
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT id, module_id, title, description, action_type, payload, status, created_at
		FROM approvals ORDER BY (status = 'pending') DESC, created_at DESC LIMIT 100
	`)
	if err != nil {
		internalError(w, err)
		return
	}
	defer rows.Close()

	type approval struct {
		ID          string          `json:"id"`
		ModuleID    string          `json:"module_id"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		ActionType  string          `json:"action_type"`
		Payload     json.RawMessage `json:"payload"`
		Status      string          `json:"status"`
		CreatedAt   time.Time       `json:"created_at"`
	}
	out := make([]approval, 0)
	for rows.Next() {
		var a approval
		if err := rows.Scan(&a.ID, &a.ModuleID, &a.Title, &a.Description, &a.ActionType, &a.Payload, &a.Status, &a.CreatedAt); err != nil {
			internalError(w, err)
			return
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvals": out})
}

func (s *Server) handleResolveApproval(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Decision string `json:"decision"` // approved | rejected
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil || (req.Decision != "approved" && req.Decision != "rejected") {
		writeErr(w, http.StatusBadRequest, "decision must be 'approved' or 'rejected'")
		return
	}
	tag, err := s.db.Exec(r.Context(),
		`UPDATE approvals SET status = $1, resolved_at = NOW() WHERE id = $2 AND status = 'pending'`,
		req.Decision, id,
	)
	if err != nil {
		internalError(w, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, 409, "approval is no longer pending")
		return
	}
	if env, err := sdk.NewEnvelope(uuid.NewString(), sdk.SubjectApprovalResolved, "core", map[string]string{
		"approval_id": id,
		"decision":    req.Decision,
	}); err == nil {
		_, _ = s.bus.JS.Publish(sdk.SubjectApprovalResolved, env)
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "status": req.Decision})
}

// handleGlobalSearch fans out across all active modules advertising search support.
func (s *Server) handleGlobalSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, sdk.SearchResponse{Query: q, Results: []sdk.SearchResult{}})
		return
	}

	mods := s.modMgr.List(r.Context())
	var wg sync.WaitGroup
	var mu sync.Mutex
	results := make([]sdk.SearchResult, 0)

	for _, rec := range mods {
		if rec.Status != "active" || !rec.Manifest.Search.Enabled || rec.Endpoint == "" {
			continue
		}
		wg.Add(1)
		go func(mod *modules.ModuleRecord) {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			defer cancel()
			ep := mod.Manifest.Search.Endpoint
			if ep == "" {
				ep = "/search"
			}
			target := strings.TrimRight(mod.Endpoint, "/") + "/" + strings.TrimLeft(ep, "/") + "?q=" + url.QueryEscape(q)
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
			if err != nil {
				return
			}
			tok, err := s.modMgr.IssueTokenFor(mod, auth.UserFromContext(r.Context()))
			if err != nil {
				return
			}
			req.Header.Set(sdk.HeaderModuleToken, tok)
			resp, err := s.httpCli.Do(req)
			if err != nil {
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
			var sr sdk.SearchResponse
			if json.Unmarshal(body, &sr) == nil {
				mu.Lock()
				results = append(results, sr.Results...)
				mu.Unlock()
			}
		}(rec)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score == results[j].Score {
			return results[i].Timestamp.After(results[j].Timestamp)
		}
		return results[i].Score > results[j].Score
	})
	writeJSON(w, http.StatusOK, sdk.SearchResponse{Query: q, Results: results})
}

func (s *Server) spaHandler() http.Handler {
	files := http.FS(os.DirFS(s.cfg.WebDir))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.WebDir == "" || strings.Contains(r.URL.Path, "\\") {
			http.NotFound(w, r)
			return
		}
		for _, name := range []string{r.URL.Path, "/index.html"} {
			file, err := files.Open(name)
			if err != nil {
				continue
			}
			info, err := file.Stat()
			if err == nil && info.Mode().IsRegular() {
				defer file.Close()
				http.ServeContent(w, r, info.Name(), info.ModTime(), file)
				return
			}
			file.Close()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"service":"homecore-core","message":"Web UI not built yet. Run 'cd web && npm install && npm run build'."}`))
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
