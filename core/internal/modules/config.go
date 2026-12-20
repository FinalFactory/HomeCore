package modules

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

// maxUserEnvKeys bounds how many variables one module may carry.
const maxUserEnvKeys = 64

// SecretState tells a client that a secret exists without revealing it.
type SecretState struct {
	Configured bool `json:"configured"`
}

// ModuleConfig is the administrator-editable environment of a managed module
// container. Env never holds a secret value; secrets are reported by name only.
type ModuleConfig struct {
	ModuleID string `json:"module_id"`
	// Image is the reference the running container was created from.
	Image   string                 `json:"image"`
	Env     map[string]string      `json:"env"`
	Secrets map[string]SecretState `json:"secrets"`
	// Keys lists the configurable variables. It is empty for a free-form module,
	// which accepts any safe, non-reserved variable.
	Keys []string `json:"keys"`
	// Overridden lists the variables an administrator set; the rest are defaults.
	Overridden []string `json:"overridden"`
	FreeForm   bool     `json:"free_form"`
}

// secretEnvKeys are the configurable variables that always hold credentials.
var secretEnvKeys = map[string]bool{
	"LLM_API_KEY":        true,
	"TAILSCALE_AUTH_KEY": true,
}

// secretEnvWords mark a free-form variable as a credential when one of the
// underscore-separated words of its name matches.
var secretEnvWords = map[string]bool{
	"KEY": true, "APIKEY": true, "SECRET": true, "SECRETS": true, "TOKEN": true,
	"PASSWORD": true, "PASSWD": true, "PASS": true, "PWD": true,
	"CREDENTIAL": true, "CREDENTIALS": true, "PRIVATE": true,
}

// isSecretEnvKey reports whether a variable's value must never leave Core.
// Unknown names err on the side of secrecy: SORT_KEY is masked, MAX_TOKENS is not.
func isSecretEnvKey(key string) bool {
	if secretEnvKeys[key] || reservedEnvKeys[key] {
		return true
	}
	for _, word := range strings.Split(key, "_") {
		if secretEnvWords[word] {
			return true
		}
	}
	return false
}

// containerEnv parses a container's KEY=value list, skipping empty values.
func containerEnv(info *containerInspect) map[string]string {
	out := make(map[string]string, len(info.Config.Env))
	for _, kv := range info.Config.Env {
		if k, v, ok := strings.Cut(kv, "="); ok && v != "" {
			out[k] = v
		}
	}
	return out
}

// moduleUserEnv returns the variables an administrator set on a managed
// container, which an update or reconfiguration has to carry over.
//
// New containers record those keys in a label. Containers created before the
// label existed fall back to the configurable keys of a core module, or for
// any other module to every safe variable the image does not define itself.
func (m *Manager) moduleUserEnv(ctx context.Context, moduleID string, info *containerInspect) map[string]string {
	allowed := allowedUserEnvKeys(moduleID)
	recorded, labelled := info.Config.Labels[labelUserEnv]
	var keep func(key, value string) bool
	switch {
	case labelled:
		keys := map[string]bool{}
		for _, k := range strings.Split(recorded, ",") {
			keys[k] = true
		}
		keep = func(key, _ string) bool { return keys[key] && (allowed == nil || allowed[key]) }
	case allowed != nil:
		keep = func(key, _ string) bool { return allowed[key] }
	default:
		fromImage := map[string]bool{}
		if imageEnv, err := m.docker.ImageEnv(ctx, info.Image); err == nil {
			for _, kv := range imageEnv {
				fromImage[kv] = true
			}
		}
		keep = func(key, value string) bool { return !fromImage[key+"="+value] }
	}

	out := map[string]string{}
	for k, v := range containerEnv(info) {
		if reservedEnvKeys[k] || !safeEnvKeyPattern.MatchString(k) || !keep(k, v) {
			continue
		}
		out[k] = v
	}
	return out
}

// managedContainer resolves a module to its catalog entry and inspected,
// verified container.
func (m *Manager) managedContainer(ctx context.Context, id string) (*ModuleRecord, *containerInspect, error) {
	if !m.docker.Available() {
		return nil, nil, fmt.Errorf("%w: %s", ErrDockerUnavailable, m.docker.Error())
	}
	rec := m.Get(id)
	if rec == nil {
		return nil, nil, ErrNotFound
	}
	if rec.Manifest.Runtime.Type != "container" {
		return nil, nil, ErrNotContainer
	}
	existing, err := m.docker.FindModuleContainer(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if existing == nil {
		return nil, nil, ErrNotInstalled
	}
	info, err := m.docker.verifyManaged(ctx, existing.ID, id)
	if err != nil {
		return nil, nil, err
	}
	return rec, info, nil
}

// GetModuleConfig reports the editable environment of a module's container.
func (m *Manager) GetModuleConfig(ctx context.Context, id string) (*ModuleConfig, error) {
	_, info, err := m.managedContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	allowed := allowedUserEnvKeys(id)
	overrides := m.moduleUserEnv(ctx, id, info)
	cfg := &ModuleConfig{
		ModuleID:   id,
		Image:      info.Config.Image,
		Env:        map[string]string{},
		Secrets:    map[string]SecretState{},
		Keys:       make([]string, 0, len(allowed)),
		Overridden: make([]string, 0, len(overrides)),
		FreeForm:   allowed == nil,
	}
	for k := range overrides {
		cfg.Overridden = append(cfg.Overridden, k)
	}
	sort.Strings(cfg.Overridden)

	// A core module shows what is in effect for each configurable key, default
	// or not. A free-form module shows only what the administrator set.
	effective := overrides
	if allowed != nil {
		effective = map[string]string{}
		current := containerEnv(info)
		for k := range allowed {
			cfg.Keys = append(cfg.Keys, k)
			if isSecretEnvKey(k) {
				cfg.Secrets[k] = SecretState{}
			}
			if v, ok := current[k]; ok {
				effective[k] = v
			}
		}
		sort.Strings(cfg.Keys)
	}
	for k, v := range effective {
		if isSecretEnvKey(k) {
			cfg.Secrets[k] = SecretState{Configured: true}
			continue
		}
		cfg.Env[k] = v
	}
	return cfg, nil
}

// UpdateModuleConfig applies changes to a module's environment and recreates
// its container on the image it already runs, so a save never upgrades it.
//
// A key that is absent keeps its value. A nil or blank value removes the
// override, which restores Core's default, except that a blank secret keeps
// the stored secret: clients never see it and so cannot send it back.
func (m *Manager) UpdateModuleConfig(ctx context.Context, id string, changes map[string]*string) (*ModuleRecord, error) {
	rec, info, err := m.managedContainer(ctx, id)
	if err != nil {
		return nil, err
	}
	if rec.Status == "pending_approval" {
		// Recreating the container activates the module, which would approve
		// the pending manifest behind the administrator's back.
		return nil, fmt.Errorf("%w: approve the pending changes of %s before changing its configuration", ErrInvalid, id)
	}

	env := m.moduleUserEnv(ctx, id, info)
	oldOpenAIBase := env["OPENAI_BASE_URL"]
	newLLMKeySupplied := false
	for key, value := range changes {
		next := ""
		if value != nil {
			next = strings.TrimSpace(*value)
		}
		if err := checkUserEnvVar(id, key, next); err != nil {
			return nil, err
		}
		switch {
		case value != nil && next == "" && isSecretEnvKey(key):
		case next == "":
			delete(env, key)
		default:
			if key == "LLM_API_KEY" {
				newLLMKeySupplied = true
			}
			env[key] = next
		}
	}
	// Never carry a hidden LLM_API_KEY across an OPENAI_BASE_URL destination change.
	if id == "core.llm-sorter" && env["OPENAI_BASE_URL"] != oldOpenAIBase && !newLLMKeySupplied {
		delete(env, "LLM_API_KEY")
	}
	if len(env) > maxUserEnvKeys {
		return nil, fmt.Errorf("%w: at most %d env vars can be configured", ErrInvalid, maxUserEnvKeys)
	}

	return m.InstallModule(ctx, id, InstallOptions{
		Image:       info.Config.Image,
		Env:         env,
		keepStopped: rec.Status == "disabled" && !info.State.Running,
	})
}
