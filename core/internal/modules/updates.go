package modules

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

type ModuleUpdateStatus struct {
	ModuleID        string `json:"module_id"`
	Name            string `json:"name"`
	CurrentImage    string `json:"current_image"`
	TargetImage     string `json:"target_image"`
	CurrentDigest   string `json:"current_digest,omitempty"`
	RemoteDigest    string `json:"remote_digest,omitempty"`
	UpdateAvailable bool   `json:"update_available"`
	Error           string `json:"error,omitempty"`
}

type UpdateCheckReport struct {
	CheckedAt        time.Time            `json:"checked_at"`
	UpdatesAvailable int                  `json:"updates_available"`
	Results          []ModuleUpdateStatus `json:"results"`
}

type ModuleUpdateResult struct {
	ModuleID string        `json:"module_id"`
	Name     string        `json:"name"`
	Updated  bool          `json:"updated"`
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

// CheckModuleUpdates checks every installed container module in parallel against
// its target image reference and remote registry manifest digest without pulling layers.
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
		if r.UpdateAvailable {
			updates++
		}
	}
	return &UpdateCheckReport{
		CheckedAt:        time.Now().UTC(),
		UpdatesAvailable: updates,
		Results:          results,
	}, nil
}

func (m *Manager) checkSingleModuleUpdate(ctx context.Context, mod *ModuleRecord) ModuleUpdateStatus {
	st := ModuleUpdateStatus{
		ModuleID:     mod.ID,
		Name:         mod.Name,
		CurrentImage: mod.Container.Image,
	}
	targetImage, err := m.resolveModuleImage(mod, "")
	if err != nil {
		st.Error = err.Error()
		return st
	}
	st.TargetImage = targetImage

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
		if !imageChanged {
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

// UpdateAllModules updates the specified module IDs, or every installed module
// that has an available update (or all installed modules when force is true).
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
			if item.UpdateAvailable {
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
	return out, nil
}
