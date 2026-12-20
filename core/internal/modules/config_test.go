package modules

import (
	"encoding/json"
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

const (
	testMasterKey      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testInternalSecret = "internal-secret-123"
	testDatabaseURL    = "postgres://homecore:db-password@postgres:5432/homecore"
	testLLMKey         = "sk-live-do-not-leak"
)

func ptr(s string) *string { return &s }

// configTestManager returns a manager backed by a fake engine, with the LLM
// sorter (a core module with a fixed key list) and a free-form community module.
func configTestManager(t *testing.T) (*Manager, *fakeDocker) {
	t.Helper()
	fd := newFakeDocker()
	srv := httptest.NewServer(fd.handler())
	t.Cleanup(srv.Close)
	mgr := NewManager(nil, nil, srv.URL)
	if !mgr.DockerAvailable() {
		t.Fatalf("fake docker unavailable: %s", mgr.DockerError())
	}
	mgr.SetRuntimeOptions(RuntimeOptions{
		DatabaseURL:        testDatabaseURL,
		MasterKeyHex:       testMasterKey,
		InternalSecret:     testInternalSecret,
		DefaultOllamaURL:   "http://192.168.1.10:11434",
		DefaultOllamaModel: "qwen3.5:4b",
	})
	mgr.cache["core.llm-sorter"] = &ModuleRecord{
		ID: "core.llm-sorter", Name: "Mail Sorter", Version: "0.1.0", Status: "available",
		Manifest: sdk.Manifest{
			ID: "core.llm-sorter", Name: "Mail Sorter", Version: "0.1.0",
			Runtime:      sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/example/homecore-llm-sorter:0.1.0", Port: 8083},
			Dependencies: sdk.DependencyConfig{Database: true},
			Permissions:  sdk.Permissions{Events: sdk.EventPermissions{Subscribe: []string{"mail.received"}}},
		},
	}
	mgr.cache["community.notes"] = &ModuleRecord{
		ID: "community.notes", Name: "Notes", Version: "1.0.0", Status: "available",
		Manifest: sdk.Manifest{
			ID: "community.notes", Name: "Notes", Version: "1.0.0",
			Runtime: sdk.RuntimeConfig{Type: "container", Image: "ghcr.io/example/notes:1.0.0", Port: 8090},
		},
	}
	return mgr, fd
}

func envOf(t *testing.T, fd *fakeDocker, rec *ModuleRecord) map[string]string {
	t.Helper()
	if rec == nil || rec.Container == nil {
		t.Fatalf("module has no container: %+v", rec)
	}
	out := map[string]string{}
	for _, kv := range fd.containers[rec.Container.ID].Env {
		k, v, _ := strings.Cut(kv, "=")
		out[k] = v
	}
	return out
}

func TestSecretEnvKeys(t *testing.T) {
	for key, want := range map[string]bool{
		"LLM_API_KEY":              true,
		"TAILSCALE_AUTH_KEY":       true,
		"HOMECORE_MASTER_KEY":      true,
		"HOMECORE_INTERNAL_SECRET": true,
		"DATABASE_URL":             true,
		"NOTES_TOKEN":              true,
		"SMTP_PASSWORD":            true,
		"DB_PASS":                  true,
		"CLIENT_SECRET":            true,
		"KEY":                      true,
		"OLLAMA_URL":               false,
		"OLLAMA_MODEL":             false,
		"OPENAI_BASE_URL":          false,
		"MAIL_INITIAL_SYNC_DAYS":   false,
		"MAX_TOKENS":               false,
		"KEYBOARD_LAYOUT":          false,
		"PASSTHROUGH_MODE":         false,
	} {
		if got := isSecretEnvKey(key); got != want {
			t.Errorf("isSecretEnvKey(%q) = %v, want %v", key, got, want)
		}
	}
}

func TestModuleConfigMasksSecrets(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()

	if _, err := mgr.GetModuleConfig(ctx, "community.missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown module: %v", err)
	}
	if _, err := mgr.GetModuleConfig(ctx, "core.llm-sorter"); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("module without a container: %v", err)
	}

	rec, err := mgr.InstallModule(ctx, "core.llm-sorter", InstallOptions{
		Env: map[string]string{"OLLAMA_URL": "http://10.0.0.5:11434", "LLM_API_KEY": testLLMKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The container really holds every secret, so the checks below mean something.
	env := envOf(t, fd, rec)
	if env["LLM_API_KEY"] != testLLMKey || env["HOMECORE_INTERNAL_SECRET"] != testInternalSecret || env["DATABASE_URL"] != testDatabaseURL {
		t.Fatalf("container env lacks the secrets under test: %v", env)
	}

	cfg, err := mgr.GetModuleConfig(ctx, "core.llm-sorter")
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := map[string]string{
		"OLLAMA_URL":      "http://10.0.0.5:11434",
		"OLLAMA_MODEL":    "qwen3.5:4b",
		"OPENAI_BASE_URL": "https://api.openai.com",
	}
	if len(cfg.Env) != len(wantEnv) {
		t.Fatalf("env = %v, want %v", cfg.Env, wantEnv)
	}
	for k, v := range wantEnv {
		if cfg.Env[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, cfg.Env[k], v)
		}
	}
	if len(cfg.Secrets) != 1 || !cfg.Secrets["LLM_API_KEY"].Configured {
		t.Errorf("secrets = %v", cfg.Secrets)
	}
	if cfg.ModuleID != "core.llm-sorter" || cfg.Image != "ghcr.io/example/homecore-llm-sorter:0.1.0" || cfg.FreeForm {
		t.Errorf("config header = %+v", cfg)
	}
	if !slices.Equal(cfg.Keys, []string{"LLM_API_KEY", "OLLAMA_MODEL", "OLLAMA_URL", "OPENAI_BASE_URL"}) {
		t.Errorf("keys = %v", cfg.Keys)
	}
	if !slices.Equal(cfg.Overridden, []string{"LLM_API_KEY", "OLLAMA_URL"}) {
		t.Errorf("overridden = %v", cfg.Overridden)
	}

	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{testLLMKey, testInternalSecret, testMasterKey, testDatabaseURL, "db-password", "HOMECORE_", "DATABASE_URL", "CORE_URL", "NATS_URL", "MAIL_URL"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("config response leaks %q: %s", secret, raw)
		}
	}

	// A secret that is not set is reported as such, still without a value.
	if _, err := mgr.UpdateModuleConfig(ctx, "core.llm-sorter", map[string]*string{"LLM_API_KEY": nil}); err != nil {
		t.Fatal(err)
	}
	cfg, err = mgr.GetModuleConfig(ctx, "core.llm-sorter")
	if err != nil {
		t.Fatal(err)
	}
	if state, ok := cfg.Secrets["LLM_API_KEY"]; !ok || state.Configured {
		t.Errorf("removed secret reported as %v (present %v)", state, ok)
	}
}

func TestUpdateModuleConfig(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()
	const id = "core.llm-sorter"

	if _, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{"OLLAMA_MODEL": ptr("llama3")}); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("module without a container: %v", err)
	}
	installed, err := mgr.InstallModule(ctx, id, InstallOptions{
		Env: map[string]string{"OLLAMA_URL": "http://10.0.0.5:11434", "LLM_API_KEY": testLLMKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	pulls := len(fd.pulled)

	// Change one value and send the secret blank, as a form that never saw it does.
	updated, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{
		"OLLAMA_MODEL": ptr("  llama3:8b  "),
		"LLM_API_KEY":  ptr(""),
	})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Container.ID == installed.Container.ID {
		t.Fatal("container was not recreated")
	}
	if len(fd.containers) != 3 { // Core itself, the unmanaged bystander, and the module
		t.Fatalf("old container left behind: %d containers", len(fd.containers))
	}
	if updated.Container.State != "running" || updated.Status != "active" {
		t.Fatalf("module not running after save: %+v", updated.Container)
	}
	env := envOf(t, fd, updated)
	for k, want := range map[string]string{
		"OLLAMA_MODEL":             "llama3:8b",
		"OLLAMA_URL":               "http://10.0.0.5:11434",
		"LLM_API_KEY":              testLLMKey,
		"HOMECORE_INTERNAL_SECRET": testInternalSecret,
		"DATABASE_URL":             testDatabaseURL,
		"HOMECORE_MODULE_ID":       id,
	} {
		if env[k] != want {
			t.Errorf("env[%s] = %q, want %q", k, env[k], want)
		}
	}
	container := fd.containers[updated.Container.ID]
	if container.Image != "ghcr.io/example/homecore-llm-sorter:0.1.0" {
		t.Errorf("image changed to %s", container.Image)
	}
	if len(fd.pulled) != pulls {
		t.Errorf("saving the configuration pulled an image: %v", fd.pulled[pulls:])
	}
	if got := container.Labels[labelUserEnv]; got != "LLM_API_KEY,OLLAMA_MODEL,OLLAMA_URL" {
		t.Errorf("recorded overrides = %q", got)
	}
	if !slices.Contains(container.CapDrop, "ALL") || !slices.Contains(container.SecOpt, "no-new-privileges:true") {
		t.Errorf("recreated container lost its hardening: %+v", container)
	}

	// Blank and null both drop an override, which brings Core's default back.
	updated, err = mgr.UpdateModuleConfig(ctx, id, map[string]*string{"OLLAMA_URL": ptr(" "), "OLLAMA_MODEL": nil})
	if err != nil {
		t.Fatal(err)
	}
	env = envOf(t, fd, updated)
	if env["OLLAMA_URL"] != "http://192.168.1.10:11434" || env["OLLAMA_MODEL"] != "qwen3.5:4b" || env["LLM_API_KEY"] != testLLMKey {
		t.Errorf("defaults not restored: %v", env)
	}

	// Null is the only way to remove a secret.
	updated, err = mgr.UpdateModuleConfig(ctx, id, map[string]*string{"LLM_API_KEY": nil})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := envOf(t, fd, updated)["LLM_API_KEY"]; ok {
		t.Error("secret survived removal")
	}

	// Nothing a client sends may reach a reserved or foreign variable.
	before := updated.Container.ID
	for name, changes := range map[string]map[string]*string{
		"reserved database url":   {"DATABASE_URL": ptr("postgres://evil")},
		"reserved master key":     {"HOMECORE_MASTER_KEY": ptr("00")},
		"reserved internal token": {"HOMECORE_INTERNAL_SECRET": ptr("x")},
		"reserved key removal":    {"HOMECORE_INTERNAL_SECRET": nil},
		"key of another module":   {"TAILSCALE_AUTH_KEY": ptr("tskey")},
		"unknown key":             {"SOMETHING_ELSE": ptr("1")},
		"lowercase key":           {"ollama_url": ptr("http://x")},
		"key with equals sign":    {"OLLAMA_URL=X": ptr("1")},
		"newline in value":        {"OLLAMA_URL": ptr("http://x\nDATABASE_URL=postgres://evil")},
		"nul in value":            {"OLLAMA_URL": ptr("http://x\x00")},
		"oversized value":         {"OLLAMA_URL": ptr(strings.Repeat("a", maxUserEnvValue+1))},
		"valid and invalid mixed": {"OLLAMA_MODEL": ptr("llama3"), "CORE_URL": ptr("http://evil")},
	} {
		if _, err := mgr.UpdateModuleConfig(ctx, id, changes); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: got %v, want ErrInvalid", name, err)
		}
	}
	current, err := mgr.docker.FindModuleContainer(ctx, id)
	if err != nil || current == nil || current.ID != before {
		t.Fatalf("a rejected change recreated the container: %+v %v", current, err)
	}
	if env := envOf(t, fd, updated); env["OLLAMA_MODEL"] != "qwen3.5:4b" || env["DATABASE_URL"] != testDatabaseURL {
		t.Errorf("a rejected change altered the environment: %v", env)
	}

	// A pending manifest change must be approved on its own, not by a config save.
	mgr.cache[id].Status = "pending_approval"
	if _, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{"OLLAMA_MODEL": ptr("llama3")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("pending module: got %v, want ErrInvalid", err)
	}
	if mgr.Get(id).Status != "pending_approval" {
		t.Errorf("config save approved a pending module: %s", mgr.Get(id).Status)
	}
}

func TestUpdateModuleConfigKeepsStoppedModuleStopped(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()
	const id = "core.llm-sorter"
	if _, err := mgr.InstallModule(ctx, id, InstallOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.StopModule(ctx, id); err != nil {
		t.Fatal(err)
	}
	updated, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{"OLLAMA_MODEL": ptr("llama3")})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != "disabled" || updated.Container == nil || updated.Container.State == "running" {
		t.Fatalf("stopped module was started: status=%s container=%+v", updated.Status, updated.Container)
	}
	if env := envOf(t, fd, updated); env["OLLAMA_MODEL"] != "llama3" {
		t.Errorf("configuration not applied to the stopped module: %v", env)
	}
	started, err := mgr.StartModule(ctx, id)
	if err != nil || started.Container.State != "running" || started.Status != "active" {
		t.Fatalf("start after reconfiguring: %+v %v", started, err)
	}
	if env := envOf(t, fd, started); env["OLLAMA_MODEL"] != "llama3" {
		t.Errorf("configuration lost on start: %v", env)
	}
}

func TestFreeFormModuleConfig(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()
	const id = "community.notes"
	rec, err := mgr.InstallModule(ctx, id, InstallOptions{
		Env: map[string]string{"NOTES_THEME": "dark", "NOTES_TOKEN": "t0p-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// The engine merges the image's own variables into the container's list.
	fd.containers[rec.Container.ID].Env = append(fd.containers[rec.Container.ID].Env, "PATH=/usr/local/bin:/usr/bin", "NOTES_BUILD=42")

	cfg, err := mgr.GetModuleConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FreeForm || len(cfg.Keys) != 0 {
		t.Errorf("free-form flags = %+v", cfg)
	}
	if len(cfg.Env) != 1 || cfg.Env["NOTES_THEME"] != "dark" {
		t.Errorf("env = %v", cfg.Env)
	}
	if len(cfg.Secrets) != 1 || !cfg.Secrets["NOTES_TOKEN"].Configured {
		t.Errorf("secrets = %v", cfg.Secrets)
	}
	if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "t0p-secret") {
		t.Errorf("config response leaks the token: %s", raw)
	}

	updated, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{"NOTES_LANG": ptr("de"), "NOTES_THEME": nil})
	if err != nil {
		t.Fatal(err)
	}
	env := envOf(t, fd, updated)
	if env["NOTES_LANG"] != "de" || env["NOTES_TOKEN"] != "t0p-secret" {
		t.Errorf("env after update = %v", env)
	}
	for _, gone := range []string{"NOTES_THEME", "PATH", "NOTES_BUILD", "DATABASE_URL", "HOMECORE_MASTER_KEY", "HOMECORE_INTERNAL_SECRET"} {
		if _, ok := env[gone]; ok {
			t.Errorf("%s must not be set on the recreated container: %v", gone, env)
		}
	}
	if _, err := mgr.UpdateModuleConfig(ctx, id, map[string]*string{"HOMECORE_MASTER_KEY": ptr("00")}); !errors.Is(err, ErrInvalid) {
		t.Errorf("reserved key on a free-form module: %v", err)
	}

	tooMany := map[string]*string{}
	for i := range maxUserEnvKeys + 1 {
		tooMany["NOTES_VAR_"+string(rune('A'+i/26))+string(rune('A'+i%26))] = ptr("1")
	}
	if _, err := mgr.UpdateModuleConfig(ctx, id, tooMany); !errors.Is(err, ErrInvalid) {
		t.Errorf("unbounded variable count: %v", err)
	}
}

// Containers created before overrides were recorded carry no label. Their
// update must keep what the administrator set, but not pin the image's own
// variables to the values of the old image.
func TestLegacyContainerUserEnv(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()
	const id = "community.notes"
	rec, err := mgr.InstallModule(ctx, id, InstallOptions{Env: map[string]string{"NOTES_THEME": "dark"}})
	if err != nil {
		t.Fatal(err)
	}
	legacy := fd.containers[rec.Container.ID]
	delete(legacy.Labels, labelUserEnv)
	legacy.Env = append(legacy.Env, "PATH=/usr/local/bin:/usr/bin", "NOTES_BUILD=42")
	fd.imageEnv = map[string][]string{"ghcr.io/example/notes:1.0.0": {"PATH=/usr/local/bin:/usr/bin", "NOTES_BUILD=42", "NOTES_THEME=light"}}

	cfg, err := mgr.GetModuleConfig(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Env) != 1 || cfg.Env["NOTES_THEME"] != "dark" {
		t.Fatalf("legacy env = %v", cfg.Env)
	}

	updated, err := mgr.UpdateModule(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	env := envOf(t, fd, updated)
	if env["NOTES_THEME"] != "dark" {
		t.Errorf("override lost on update: %v", env)
	}
	if _, ok := env["PATH"]; ok {
		t.Errorf("image variable pinned by update: %v", env)
	}
	if got := fd.containers[updated.Container.ID].Labels[labelUserEnv]; got != "NOTES_THEME" {
		t.Errorf("recorded overrides = %q", got)
	}
}

// An update keeps what the administrator set and picks up Core's new defaults
// for everything else.
func TestUpdateModuleFollowsNewDefaults(t *testing.T) {
	mgr, fd := configTestManager(t)
	ctx := t.Context()
	const id = "core.llm-sorter"
	if _, err := mgr.InstallModule(ctx, id, InstallOptions{Env: map[string]string{"OLLAMA_URL": "http://10.0.0.5:11434"}}); err != nil {
		t.Fatal(err)
	}
	opts := mgr.runtimeOptions()
	opts.DefaultOllamaModel = "next-model:1b"
	mgr.SetRuntimeOptions(opts)

	updated, err := mgr.UpdateModule(ctx, id, "")
	if err != nil {
		t.Fatal(err)
	}
	env := envOf(t, fd, updated)
	if env["OLLAMA_URL"] != "http://10.0.0.5:11434" || env["OLLAMA_MODEL"] != "next-model:1b" {
		t.Errorf("env after update = %v", env)
	}
}

func TestDefaultOllamaModel(t *testing.T) {
	mgr, fd := configTestManager(t)
	mgr.SetRuntimeOptions(RuntimeOptions{})
	rec, err := mgr.InstallModule(t.Context(), "core.llm-sorter", InstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got := envOf(t, fd, rec)["OLLAMA_MODEL"]; got != "qwen3.5:4b" {
		t.Errorf("default OLLAMA_MODEL = %q", got)
	}
}
