package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"sync"
	"time"

	sdk "github.com/finalfactory/finalcloud/sdk/go"
	"github.com/jackc/pgx/v5"
)

const (
	settingAutoUpdateCheck   = "auto_update_check_enabled"
	settingLastUpdateReport  = "last_update_check_report"
	autoUpdateCheckInterval  = 24 * time.Hour
	autoUpdateCheckPollEvery = 1 * time.Hour
)

type ModuleUpdateStatus struct {
	ModuleID              string `json:"module_id"`
	Name                  string `json:"name"`
	InstalledVersion      string `json:"installed_version,omitempty"`
	AvailableVersion      string `json:"available_version,omitempty"`
	RequiredCoreVersion   string `json:"required_core_version,omitempty"`
	CurrentImage          string `json:"current_image"`
	TargetImage           string `json:"target_image"`
	CurrentDigest         string `json:"current_digest,omitempty"`
	RemoteDigest          string `json:"remote_digest,omitempty"`
	UpdateAvailable       bool   `json:"update_available"`
	Compatibility         string `json:"compatibility"` // ok | core_too_low | core_too_high
	CompatibilityMessage  string `json:"compatibility_message,omitempty"`
	BlockedByCore         bool   `json:"blocked_by_core,omitempty"`
	ForceUpdateRequired   bool   `json:"force_update_required,omitempty"`
	Error                 string `json:"error,omitempty"`
}

type UpdateCheckReport struct {
	CheckedAt        time.Time            `json:"checked_at"`
	CoreVersion      string               `json:"core_version"`
	UpdatesAvailable int                  `json:"updates_available"`
	Results          []ModuleUpdateStatus `json:"results"`
}

type UpdateSettingsState struct {
	AutoCheckEnabled bool               `json:"auto_check_enabled"`
	LastReport       *UpdateCheckReport `json:"last_report,omitempty"`
}

type ModuleUpdateResult struct {
	ModuleID string        `json:"module_id"`
	Name     string        `json:"name"`
	Updated  bool          `json:"updated"`
	Forced   bool          `json:"forced,omitempty"`
	Module   *ModuleRecord `json:"module,omitempty"`
	Error    string        `json:"error,omitempty"`
}

func normalizeImageRef(image string) string {
	repo, tag, err := splitImageRef(image)
	if err != nil {
		return strings.TrimSpace(image)
	}
	if strings.HasPrefix(tag, "sha256:") {
		return repo + "@" + tag
	}
	return repo + ":" + tag
}

func extractRepoDigest(repoDigests []string, targetImage string) string {
	targetRepo, _, err := splitImageRef(targetImage)
	if err != nil {
		return ""
	}
	for _, rd := range repoDigests {
		repo, digest, ok := strings.Cut(rd, "@")
		if ok && repo == targetRepo && digest != "" {
			return digest
		}
	}
	for _, rd := range repoDigests {
		if _, digest, ok := strings.Cut(rd, "@"); ok && digest != "" {
			return digest
		}
	}
	return ""
}

func hasDigest(repoDigests []string, digest string) bool {
	if digest == "" {
		return false
	}
	suffix := "@" + digest
	for _, rd := range repoDigests {
		if strings.HasSuffix(rd, suffix) {
			return true
		}
	}
	return false
}

func (m *Manager) loadCoreSetting(ctx context.Context, key string) (string, bool, error) {
	if m.db == nil {
		return "", false, nil
	}
	var val string
	err := m.db.QueryRow(ctx, `SELECT value FROM core_settings WHERE key = $1`, key).Scan(&val)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (m *Manager) saveCoreSetting(ctx context.Context, key, value string) error {
	if m.db == nil {
		return nil
	}
	_, err := m.db.Exec(ctx, `
		INSERT INTO core_settings (key, value, updated_at)
		VALUES ($1, $2, NOW())
		ON CONFLICT (key) DO UPDATE SET value = EXCLUDED.value, updated_at = NOW()
	`, key, value)
	return err
}

// GetUpdateSettings returns whether daily automatic update checks are enabled
// along with the most recently persisted update check report (if any).
func (m *Manager) GetUpdateSettings(ctx context.Context) UpdateSettingsState {
	enabled := true
	m.updateMu.RLock()
	if m.autoCheck != nil {
		enabled = *m.autoCheck
	}
	cachedReport := m.lastReport
	m.updateMu.RUnlock()

	if val, ok, err := m.loadCoreSetting(ctx, settingAutoUpdateCheck); err == nil && ok {
		enabled = strings.EqualFold(strings.TrimSpace(val), "true")
	}

	report := cachedReport
	if report == nil {
		if raw, ok, err := m.loadCoreSetting(ctx, settingLastUpdateReport); err == nil && ok && raw != "" {
			var decoded UpdateCheckReport
			if json.Unmarshal([]byte(raw), &decoded) == nil {
				report = &decoded
			}
		}
	}
	return UpdateSettingsState{
		AutoCheckEnabled: enabled,
		LastReport:       report,
	}
}

// SetAutoUpdateCheck enables or disables the daily automatic update check.
func (m *Manager) SetAutoUpdateCheck(ctx context.Context, enabled bool) error {
	val := "false"
	if enabled {
		val = "true"
	}
	if err := m.saveCoreSetting(ctx, settingAutoUpdateCheck, val); err != nil {
		return err
	}
	m.updateMu.Lock()
	b := enabled
	m.autoCheck = &b
	m.updateMu.Unlock()
	return nil
}

func (m *Manager) persistUpdateReport(ctx context.Context, report *UpdateCheckReport) {
	if report == nil {
		return
	}
	m.updateMu.Lock()
	cp := *report
	cp.Results = append([]ModuleUpdateStatus(nil), report.Results...)
	m.lastReport = &cp
	m.updateMu.Unlock()
	if raw, err := json.Marshal(&cp); err == nil {
		_ = m.saveCoreSetting(ctx, settingLastUpdateReport, string(raw))
	}
}

// CheckModuleUpdates checks every installed container module in parallel against
// its target image reference, remote registry digest, and Core version compatibility.
func (m *Manager) CheckModuleUpdates(ctx context.Context) (*UpdateCheckReport, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	managed, err := m.docker.ListManaged(ctx)
	if err != nil {
		return nil, err
	}
	containers := make(map[string]*ContainerSummary, len(managed))
	for i := range managed {
		if id := managed[i].Labels[labelModuleID]; id != "" {
			containers[id] = managed[i].Summary()
		}
	}
	all := m.List(ctx)
	var installed []*ModuleRecord
	for _, rec := range all {
		if rec.Manifest.Runtime.Type == "container" {
			if c := containers[rec.ID]; c != nil {
				rec.Container = c
				m.enrichRecord(rec)
				installed = append(installed, rec)
			}
		}
	}

	results := make([]ModuleUpdateStatus, len(installed))
	var wg sync.WaitGroup
	for i, rec := range installed {
		wg.Add(1)
		go func(idx int, mod *ModuleRecord) {
			defer wg.Done()
			results[idx] = m.checkSingleModuleUpdate(ctx, mod)
		}(i, rec)
	}
	wg.Wait()

	sort.Slice(results, func(i, j int) bool {
		return strings.ToLower(results[i].Name) < strings.ToLower(results[j].Name)
	})
	updates := 0
	for _, r := range results {
		if (r.UpdateAvailable && !r.BlockedByCore) || r.ForceUpdateRequired {
			updates++
		}
	}
	report := &UpdateCheckReport{
		CheckedAt:        time.Now().UTC(),
		CoreVersion:      m.CoreVersion(),
		UpdatesAvailable: updates,
		Results:          results,
	}
	m.persistUpdateReport(ctx, report)
	return report, nil
}

func (m *Manager) checkSingleModuleUpdate(ctx context.Context, mod *ModuleRecord) ModuleUpdateStatus {
	coreVer := m.CoreVersion()
	st := ModuleUpdateStatus{
		ModuleID:            mod.ID,
		Name:                mod.Name,
		InstalledVersion:    mod.InstalledVersion,
		RequiredCoreVersion: strings.TrimSpace(mod.Manifest.Dependencies.CoreVersion),
		CurrentImage:        mod.Container.Image,
		Compatibility:       string(sdk.CoreCompatOK),
	}
	targetImage, err := m.resolveModuleImage(mod, "")
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.TargetImage = targetImage

	// Determine AvailableVersion without showing a stale/lower catalog version
	// when a floating tag (like :latest) already runs a newer build.
	if tagVer := versionFromImageTag(targetImage); tagVer != "" {
		st.AvailableVersion = tagVer
	} else if modVer := cleanVersionLabel(mod.Version); modVer != "" {
		if st.InstalledVersion == "" {
			st.AvailableVersion = modVer
		} else if cmp, err := sdk.CompareSemver(modVer, st.InstalledVersion); err == nil && cmp > 0 {
			st.AvailableVersion = modVer
		}
	}

	// 1. Check whether the currently installed container is too old for the running Core.
	installedCoreReq := strings.TrimSpace(mod.Container.CoreVersion)
	if installedCoreReq != "" {
		if compat, err := sdk.CheckCoreVersion(coreVer, installedCoreReq); err == nil && compat == sdk.CoreCompatTooHigh {
			st.Compatibility = string(sdk.CoreCompatTooHigh)
			st.ForceUpdateRequired = true
			st.UpdateAvailable = true
			st.CompatibilityMessage = fmt.Sprintf("Installed module (v%s) only supports Core %s (running v%s). Force update required.", firstNonEmpty(st.InstalledVersion, "unknown"), installedCoreReq, coreVer)
		}
	}

	// 2. Check whether Core is too low for the target update's required Core range.
	if st.RequiredCoreVersion != "" {
		if compat, err := sdk.CheckCoreVersion(coreVer, st.RequiredCoreVersion); err == nil && compat == sdk.CoreCompatTooLow {
			st.Compatibility = string(sdk.CoreCompatTooLow)
			st.BlockedByCore = true
			st.ForceUpdateRequired = false
			st.CompatibilityMessage = fmt.Sprintf("Update requires Core %s (running v%s). Update Core first.", st.RequiredCoreVersion, coreVer)
		}
	}

	checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	var repoDigests []string
	if info, _, err := m.docker.inspectContainer(checkCtx, mod.Container.ID); err == nil && info != nil {
		if strings.TrimSpace(info.Config.Image) != "" {
			st.CurrentImage = strings.TrimSpace(info.Config.Image)
		}
		if digests, derr := m.docker.ImageRepoDigests(checkCtx, info.Image); derr == nil {
			repoDigests = digests
			st.CurrentDigest = extractRepoDigest(digests, targetImage)
		}
	}

	imageChanged := normalizeImageRef(st.CurrentImage) != normalizeImageRef(st.TargetImage)
	if imageChanged {
		st.UpdateAvailable = true
	}

	remoteDigest, err := m.docker.RemoteImageDigest(checkCtx, targetImage)
	if err != nil {
		if !imageChanged && !st.ForceUpdateRequired {
			st.Error = fmt.Sprintf("registry check failed: %v", err)
		}
		return st
	}
	st.RemoteDigest = remoteDigest
	if !imageChanged && !hasDigest(repoDigests, remoteDigest) {
		st.UpdateAvailable = true
	}
	return st
}

// EnforceCoreCompatibility checks all installed container modules against the
// running Core version. Any module whose installed container declares a maximum
// Core version lower than the running Core (`core_too_high`) is automatically
// force-updated if its target image is compatible with the running Core.
func (m *Manager) EnforceCoreCompatibility(ctx context.Context) ([]ModuleUpdateResult, error) {
	if !m.docker.Available() {
		return nil, nil
	}
	managed, err := m.docker.ListManaged(ctx)
	if err != nil {
		return nil, err
	}
	coreVer := m.CoreVersion()
	out := make([]ModuleUpdateResult, 0)
	for i := range managed {
		id := managed[i].Labels[labelModuleID]
		if id == "" {
			continue
		}
		summary := managed[i].Summary()
		if summary == nil || summary.CoreVersion == "" {
			continue
		}
		compat, err := sdk.CheckCoreVersion(coreVer, summary.CoreVersion)
		if err != nil || compat != sdk.CoreCompatTooHigh {
			continue
		}
		rec := m.Get(id)
		if rec == nil || rec.Manifest.Runtime.Type != "container" {
			continue
		}
		// Ensure target update is compatible with this Core before force-updating.
		if req := strings.TrimSpace(rec.Manifest.Dependencies.CoreVersion); req != "" {
			if targetCompat, err := sdk.CheckCoreVersion(coreVer, req); err == nil && targetCompat != sdk.CoreCompatOK {
				out = append(out, ModuleUpdateResult{
					ModuleID: id,
					Name:     rec.Name,
					Updated:  false,
					Forced:   true,
					Error:    fmt.Sprintf("cannot force-update %s: target only supports Core %s (running v%s)", rec.Name, req, coreVer),
				})
				continue
			}
		}
		log.Printf("Core v%s exceeds installed module %s range (%s): force-updating module", coreVer, id, summary.CoreVersion)
		updated, err := m.UpdateModule(ctx, id, "")
		if err != nil {
			log.Printf("WARN: force-update of %s failed: %v", id, err)
			out = append(out, ModuleUpdateResult{ModuleID: id, Name: rec.Name, Updated: false, Forced: true, Error: err.Error()})
			continue
		}
		out = append(out, ModuleUpdateResult{ModuleID: id, Name: updated.Name, Updated: true, Forced: true, Module: updated})
	}
	return out, nil
}

// RunAutoUpdateChecker enforces Core version compatibility on startup (force-updating
// any installed modules whose max Core version was exceeded by a Core upgrade) and
// runs an update check at least once every 24 hours unless disabled in settings.
func (m *Manager) RunAutoUpdateChecker(ctx context.Context) {
	// Wait briefly for Docker networking & containers to settle after Core boot.
	select {
	case <-ctx.Done():
		return
	case <-time.After(15 * time.Second):
	}

	if m.docker.Available() {
		if forced, err := m.EnforceCoreCompatibility(ctx); err != nil {
			log.Printf("WARN: core compatibility enforcement failed: %v", err)
		} else if len(forced) > 0 {
			_, _ = m.CheckModuleUpdates(ctx)
		}
	}

	runIfDue := func() {
		if !m.docker.Available() {
			return
		}
		state := m.GetUpdateSettings(ctx)
		if !state.AutoCheckEnabled {
			return
		}
		if state.LastReport != nil && time.Since(state.LastReport.CheckedAt) < autoUpdateCheckInterval {
			return
		}
		checkCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		if report, err := m.CheckModuleUpdates(checkCtx); err != nil {
			log.Printf("WARN: daily module update check failed: %v", err)
		} else {
			log.Printf("Daily module update check complete: %d update(s) available across %d module(s)", report.UpdatesAvailable, len(report.Results))
		}
	}

	runIfDue()
	ticker := time.NewTicker(autoUpdateCheckPollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			runIfDue()
		}
	}
}

// UpdateAllModules updates the specified module IDs, or every installed module
// that has an available compatible update (or requires a Core force-update).
func (m *Manager) UpdateAllModules(ctx context.Context, moduleIDs []string, force bool) ([]ModuleUpdateResult, error) {
	if !m.docker.Available() {
		return nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}

	targets := make([]string, 0)
	if len(moduleIDs) > 0 {
		seen := map[string]bool{}
		for _, id := range moduleIDs {
			id = strings.TrimSpace(id)
			if id == "" || seen[id] {
				continue
			}
			seen[id] = true
			targets = append(targets, id)
		}
	} else if force {
		managed, err := m.docker.ListManaged(ctx)
		if err != nil {
			return nil, err
		}
		hasContainer := make(map[string]bool, len(managed))
		for i := range managed {
			if id := managed[i].Labels[labelModuleID]; id != "" {
				hasContainer[id] = true
			}
		}
		for _, rec := range m.List(ctx) {
			if rec.Manifest.Runtime.Type == "container" && hasContainer[rec.ID] {
				targets = append(targets, rec.ID)
			}
		}
	} else {
		report, err := m.CheckModuleUpdates(ctx)
		if err != nil {
			return nil, err
		}
		for _, item := range report.Results {
			if (item.UpdateAvailable && !item.BlockedByCore) || item.ForceUpdateRequired {
				targets = append(targets, item.ModuleID)
			}
		}
	}

	out := make([]ModuleUpdateResult, 0, len(targets))
	for _, id := range targets {
		name := id
		if rec := m.Get(id); rec != nil && rec.Name != "" {
			name = rec.Name
		}
		updated, err := m.UpdateModule(ctx, id, "")
		if err != nil {
			out = append(out, ModuleUpdateResult{ModuleID: id, Name: name, Updated: false, Error: err.Error()})
			continue
		}
		out = append(out, ModuleUpdateResult{ModuleID: id, Name: updated.Name, Updated: true, Module: updated})
	}
	if len(out) > 0 {
		_, _ = m.CheckModuleUpdates(ctx)
	}
	return out, nil
}
