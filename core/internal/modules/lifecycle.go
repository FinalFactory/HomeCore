package modules

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	sdk "github.com/homecore/homecore/sdk/go"
)

var (
	ErrRetentionProtected = errors.New("accounting vault protected: confirm SHA-256 of verified Z3 export")
	z3Digest              = regexp.MustCompile("^[a-fA-F0-9]{64}$")
	ErrDockerUnavailable  = errors.New("docker engine unavailable")
	ErrNotContainer       = errors.New("module runtime is not a managed container")
	ErrNotInstalled       = errors.New("module container is not installed")
	ErrCoreIncompatible   = errors.New("core version incompatible")
	safeEnvKeyPattern     = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,63}$`)
)

type InstallOptions struct {
	ManifestSHA256 *string           `json:"manifest_sha256,omitempty"`
	Image          string            `json:"image,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	PullAlways     bool              `json:"pull_always,omitempty"`
	// keepStopped recreates the container without starting it or touching the
	// catalog entry. Only Core sets it, for a module that is switched off.
	keepStopped bool
}

// maxUserEnvValue bounds one administrator-supplied variable.
const maxUserEnvValue = 4096

var reservedEnvKeys = map[string]bool{
	"CORE_URL":                 true,
	"NATS_URL":                 true,
	"DATABASE_URL":             true,
	"HOMECORE_MASTER_KEY":      true,
	"HOMECORE_INTERNAL_SECRET": true,
	"HOMECORE_MODULE_ID":       true,
	"FINANCE_URL":              true,
	"MAIL_URL":                 true,
}

func allowedUserEnvKeys(moduleID string) map[string]bool {
	switch moduleID {
	case "core.mail":
		return map[string]bool{"MAIL_INITIAL_SYNC_DAYS": true}
	case "core.llm-sorter":
		return map[string]bool{
			"OLLAMA_URL":      true,
			"OLLAMA_MODEL":    true,
			"OPENAI_BASE_URL": true,
			"LLM_API_KEY":     true,
		}
	case "core.tailscale":
		return map[string]bool{"TAILSCALE_AUTH_KEY": true}
	case "core.finance":
		return map[string]bool{"OLLAMA_URL": true, "OLLAMA_MODEL": true, "FINANCE_SYNC_INTERVAL_HOURS": true, "FINANCE_OLLAMA_ENABLED": true}
	case "core.calendar", "core.accounting":
		return map[string]bool{}
	default:
		return nil // non-core modules allow safe non-reserved uppercase env keys
	}
}

// checkUserEnvVar reports whether an administrator may set key to value on a
// module. It is the single gate for install, update and reconfiguration.
func checkUserEnvVar(moduleID, key, value string) error {
	if !safeEnvKeyPattern.MatchString(key) || reservedEnvKeys[key] {
		return fmt.Errorf("%w: env var %q is not allowed", ErrInvalid, key)
	}
	if strings.ContainsAny(value, "\r\n\x00") || len(value) > maxUserEnvValue {
		return fmt.Errorf("%w: env var %q contains invalid characters or is too long", ErrInvalid, key)
	}
	if allowed := allowedUserEnvKeys(moduleID); allowed != nil && !allowed[key] {
		return fmt.Errorf("%w: env var %q is not configurable for %s", ErrInvalid, key, moduleID)
	}
	return nil
}

func moduleAlias(moduleID string) string {
	if strings.HasPrefix(moduleID, "core.") {
		return strings.TrimPrefix(moduleID, "core.")
	}
	return strings.ReplaceAll(moduleID, ".", "-")
}

func moduleContainerName(moduleID string) string {
	return "homecore-mod-" + moduleAlias(moduleID)
}

func (m *Manager) runtimeOptions() RuntimeOptions {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.opts
}

func (m *Manager) resolveModuleImage(rec *ModuleRecord, override string) (string, error) {
	img := strings.TrimSpace(override)
	if img == "" {
		img = strings.TrimSpace(rec.Manifest.Runtime.Image)
	}
	if img == "" {
		return "", fmt.Errorf("%w: manifest defines no container image", ErrInvalid)
	}
	if strings.ContainsAny(img, " \t\r\n") {
		return "", fmt.Errorf("%w: invalid container image", ErrInvalid)
	}

	opts := m.runtimeOptions()
	if override == "" && strings.HasPrefix(rec.ID, "core.") {
		if opts.ModuleRegistry != "" {
			repo, tag, err := splitImageRef(img)
			if err != nil {
				return "", fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			imgName := path.Base(repo)
			if opts.ModuleTag != "" {
				tag = opts.ModuleTag
			}
			img = opts.ModuleRegistry + "/" + imgName + ":" + tag
		} else if opts.ModuleTag != "" {
			repo, _, err := splitImageRef(img)
			if err != nil {
				return "", fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			img = repo + ":" + opts.ModuleTag
		}
	}
	return img, nil
}

// buildModuleEnv returns the container environment for a module and the sorted
// keys the administrator overrode, which are recorded on the container.
func (m *Manager) buildModuleEnv(rec *ModuleRecord, userEnv map[string]string) ([]string, []string, error) {
	opts := m.runtimeOptions()
	envMap := map[string]string{
		"HOMECORE_MODULE_ID": rec.ID,
		"CORE_URL":           firstNonEmpty(opts.CoreInternalURL, "http://core:8080"),
	}

	if len(rec.Manifest.Permissions.Events.Subscribe) > 0 || len(rec.Manifest.Permissions.Events.Publish) > 0 {
		envMap["NATS_URL"] = firstNonEmpty(opts.NATSInternalURL, "nats://core:4222")
	}
	if rec.Manifest.Dependencies.Database && opts.DatabaseURL != "" {
		envMap["DATABASE_URL"] = opts.DatabaseURL
	}

	if rec.ID == "core.llm-sorter" || rec.ID == "core.finance" {
		envMap["OLLAMA_URL"] = firstNonEmpty(opts.DefaultOllamaURL, "http://host.docker.internal:11434")
		envMap["OLLAMA_MODEL"] = firstNonEmpty(opts.DefaultOllamaModel, "qwen3.5:4b")
	}
	switch rec.ID {
	case "core.mail", "core.finance":
		if opts.MasterKeyHex != "" {
			envMap["HOMECORE_MASTER_KEY"] = opts.MasterKeyHex
		}
		if rec.ID == "core.finance" {
			envMap["FINANCE_DATA_DIR"] = "/data/finance"
		} else {
			envMap["MAIL_INITIAL_SYNC_DAYS"] = "30"
		}
	case "core.llm-sorter", "core.accounting":
		if opts.InternalSecret != "" {
			envMap["HOMECORE_INTERNAL_SECRET"] = opts.InternalSecret
		}
		envMap["MAIL_URL"] = "http://mail:8081"
		if rec.ID == "core.accounting" {
			envMap["FINANCE_URL"] = "http://finance:8085"
			envMap["ACCOUNTING_VAULT_DIR"] = "/data/accounting-vault"
		} else {
			envMap["OPENAI_BASE_URL"] = "https://api.openai.com"
		}
	case "core.tailscale":
		envMap["TS_STATE_DIR"] = "/data/tailscale"
		if opts.TailscaleAuthKey != "" {
			envMap["TAILSCALE_AUTH_KEY"] = opts.TailscaleAuthKey
		}
	}

	userKeys := make([]string, 0, len(userEnv))
	for k, v := range userEnv {
		k = strings.TrimSpace(k)
		if err := checkUserEnvVar(rec.ID, k, v); err != nil {
			return nil, nil, err
		}
		if v == "" {
			delete(envMap, k)
			continue
		}
		envMap[k] = v
		userKeys = append(userKeys, k)
	}
	sort.Strings(userKeys)

	keys := make([]string, 0, len(envMap))
	for k := range envMap {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, k+"="+envMap[k])
	}
	return out, userKeys, nil
}

func (m *Manager) buildModuleBinds(rec *ModuleRecord) []string {
	opts := m.runtimeOptions()
	var mountTarget string
	switch rec.ID {
	case "core.mail":
		mountTarget = "/data/mail-blobs"
	case "core.finance":
		mountTarget = "/data/finance"
	case "core.accounting":
		mountTarget = "/data/accounting-vault"
	case "core.tailscale":
		mountTarget = "/data/tailscale"
	default:
		if !rec.Manifest.Dependencies.BlobStore {
			return nil
		}
		mountTarget = "/data"
	}

	alias := moduleAlias(rec.ID)
	if opts.DataHostDir != "" {
		hostBase := strings.TrimRight(opts.DataHostDir, "/\\")
		return []string{hostBase + "/modules/" + alias + ":" + mountTarget}
	}
	return []string{"homecore-mod-" + alias + ":" + mountTarget}
}

func (m *Manager) setModuleStatus(ctx context.Context, id, status, endpoint string) error {
	if m.db == nil {
		m.mu.Lock()
		if rec := m.cache[id]; rec != nil {
			rec.Status = status
			if endpoint != "" {
				rec.Endpoint = endpoint
			}
		}
		m.mu.Unlock()
		return nil
	}
	var err error
	if endpoint != "" {
		_, err = m.db.Exec(ctx, `UPDATE modules SET status = $1, endpoint = $2, updated_at = NOW() WHERE id = $3`, status, endpoint, id)
	} else {
		_, err = m.db.Exec(ctx, `UPDATE modules SET status = $1, updated_at = NOW() WHERE id = $2`, status, id)
	}
	return err
}

func (m *Manager) syncContainerState(ctx context.Context, id string) *ModuleRecord {
	var summary *ContainerSummary
	if m.docker.Available() {
		if c, err := m.docker.FindModuleContainer(ctx, id); err == nil && c != nil {
			summary = c.Summary()
		}
	}
	rec := m.Get(id)
	if rec == nil {
		return nil
	}
	healthy := m.checkHealth(ctx, rec)
	m.mu.Lock()
	if cur := m.cache[id]; cur != nil {
		cur.Container = summary
		cur.Healthy = healthy
		cp := *cur
		if summary != nil {
			cc := *summary
			cp.Container = &cc
		}
		m.mu.Unlock()
		m.enrichRecord(&cp)
		return &cp
	}
	m.mu.Unlock()
	return rec
}

func (m *Manager) InstallModule(ctx context.Context, id string, req InstallOptions) (*ModuleRecord, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, ErrNotFound
	}
	if rec.Manifest.Runtime.Type != "container" {
		return nil, ErrNotContainer
	}

	if req.ManifestSHA256 != nil && *req.ManifestSHA256 != rec.ManifestSHA256 {
		return nil, ErrChanged
	}
	coreVer := m.CoreVersion()
	checkCompat := func(constraint string) error {
		if strings.TrimSpace(constraint) == "" {
			return nil
		}
		status, err := sdk.CheckCoreVersion(coreVer, constraint)
		if err != nil {
			return nil
		}
		if status == sdk.CoreCompatTooLow {
			return fmt.Errorf("%w: %s requires Core %s (running v%s); update Core first", ErrCoreIncompatible, rec.Name, constraint, coreVer)
		}
		return nil
	}
	if err := checkCompat(rec.Manifest.Dependencies.CoreVersion); err != nil {
		return nil, err
	}
	image, err := m.resolveModuleImage(rec, req.Image)
	if err != nil {
		return nil, err
	}
	env, userEnvKeys, err := m.buildModuleEnv(rec, req.Env)
	if err != nil {
		return nil, err
	}
	opts := m.runtimeOptions()
	primaryNet, extraNets, err := m.docker.EnsureCoreNetwork(ctx, opts.DockerNetwork)
	if err != nil {
		return nil, fmt.Errorf("ensure docker network: %w", err)
	}

	alias := moduleAlias(rec.ID)
	spec := ContainerSpec{
		ModuleID:            rec.ID,
		Version:             rec.Version,
		CoreVersion:         rec.Manifest.Dependencies.CoreVersion,
		Name:                moduleContainerName(rec.ID),
		Alias:               alias,
		Image:               image,
		Env:                 env,
		UserEnvKeys:         userEnvKeys,
		NoStart:             req.keepStopped,
		Binds:               m.buildModuleBinds(rec),
		MemoryLimitMB:       rec.Manifest.Runtime.Resources.MemoryLimitMB,
		PullAlways:          req.PullAlways,
		Network:             primaryNet,
		ExtraNetworks:       extraNets,
		ValidateCoreVersion: checkCompat,
	}

	if _, err := m.docker.CreateAndStartModule(ctx, spec); err != nil {
		return nil, err
	}
	if req.keepStopped {
		return m.syncContainerState(ctx, rec.ID), nil
	}

	endpoint := fmt.Sprintf("http://%s:%d", alias, rec.Manifest.Runtime.Port)
	// Keep failed installs in the catalog. Only grant capabilities once Docker
	// succeeds, and only for the manifest used to construct this container.
	if m.db != nil {
		if _, err := m.activateModule(ctx, id, &rec.ManifestSHA256, endpoint); err != nil {
			return nil, err
		}
	} else {
		m.mu.Lock()
		current := m.cache[id]
		if current == nil || current.ManifestSHA256 != rec.ManifestSHA256 {
			m.mu.Unlock()
			return nil, ErrChanged
		}
		current.Status = "active"
		current.Endpoint = endpoint
		current.ApprovedPermissions = current.Manifest.Permissions
		current.PendingPermissions = nil
		m.mu.Unlock()
	}
	return m.syncContainerState(ctx, rec.ID), nil
}

func (m *Manager) StartModule(ctx context.Context, id string) (*ModuleRecord, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, ErrNotFound
	}
	if rec.Manifest.Runtime.Type != "container" {
		return nil, ErrNotContainer
	}
	existing, err := m.docker.FindModuleContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return m.InstallModule(ctx, id, InstallOptions{})
	}
	if err := m.docker.StartContainer(ctx, existing.ID, id); err != nil {
		return nil, err
	}
	if err := m.setModuleStatus(ctx, id, "active", ""); err != nil {
		return nil, err
	}
	if m.db != nil {
		if _, err := m.refresh(ctx, id); err != nil {
			return nil, err
		}
	}
	return m.syncContainerState(ctx, id), nil
}

func (m *Manager) StopModule(ctx context.Context, id string) (*ModuleRecord, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, ErrNotFound
	}
	existing, err := m.docker.FindModuleContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotInstalled
	}
	if err := m.docker.StopContainer(ctx, existing.ID, id); err != nil {
		return nil, err
	}
	if err := m.setModuleStatus(ctx, id, "disabled", ""); err != nil {
		return nil, err
	}
	if m.db != nil {
		if _, err := m.refresh(ctx, id); err != nil {
			return nil, err
		}
	}
	return m.syncContainerState(ctx, id), nil
}

func (m *Manager) RestartModule(ctx context.Context, id string) (*ModuleRecord, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, ErrNotFound
	}
	existing, err := m.docker.FindModuleContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotInstalled
	}
	if err := m.docker.RestartContainer(ctx, existing.ID); err != nil {
		return nil, err
	}
	return m.syncContainerState(ctx, id), nil
}

func (m *Manager) UpdateModule(ctx context.Context, id, imageOverride string) (*ModuleRecord, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	preserved := map[string]string{}
	if existing, err := m.docker.FindModuleContainer(ctx, id); err == nil && existing != nil {
		if info, _, err := m.docker.inspectContainer(ctx, existing.ID); err == nil && info != nil {
			preserved = m.moduleUserEnv(ctx, id, info)
		}
	}
	return m.InstallModule(ctx, id, InstallOptions{
		Image:      imageOverride,
		Env:        preserved,
		PullAlways: true,
	})
}

func (m *Manager) UninstallModule(ctx context.Context, id string, purgeData bool) (*ModuleRecord, error) {
	return m.UninstallModuleWithConfirm(ctx, id, purgeData, "")
}

// An operator must download and verify the Z3 export before confirming a vault purge.
func (m *Manager) UninstallModuleWithConfirm(ctx context.Context, id string, purgeData bool, confirm string) (*ModuleRecord, error) {
	if id == "core.accounting" && purgeData && !z3Digest.MatchString(confirm) {
		return nil, ErrRetentionProtected
	}
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, ErrNotFound
	}
	existing, err := m.docker.FindModuleContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing != nil {
		_ = m.docker.StopContainer(ctx, existing.ID, id)
		if err := m.docker.RemoveContainer(ctx, existing.ID, id, purgeData); err != nil {
			return nil, err
		}
	}
	status := "disabled"
	if strings.HasPrefix(id, "core.") {
		status = "available"
	}
	if err := m.setModuleStatus(ctx, id, status, ""); err != nil {
		return nil, err
	}
	if m.db != nil {
		if _, err := m.refresh(ctx, id); err != nil {
			return nil, err
		}
	}
	return m.syncContainerState(ctx, id), nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
