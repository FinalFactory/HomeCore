package modules

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/homecore/homecore/core/internal/config"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestDefaultEndpoints(t *testing.T) {
	t.Setenv("HOMECORE_DEV", "1")
	t.Setenv("HOMECORE_MASTER_KEY", "")
	for _, name := range []string{"MAIL", "CALENDAR", "LLM", "TAILSCALE"} {
		t.Setenv("HOMECORE_"+name+"_URL", "")
	}
	cfg := config.Load()
	for _, tc := range []struct{ override, endpoint string }{
		{cfg.MailURL, "http://mail:8081"},
		{cfg.CalendarURL, "http://calendar:8082"},
		{cfg.LLMURL, "http://llm-sorter:8083"},
		{cfg.TailscaleURL, "http://tailscale:8084"},
	} {
		endpoint, err := endpointFor(&sdk.Manifest{Runtime: sdk.RuntimeConfig{Endpoint: tc.endpoint}}, tc.override, true)
		if err != nil || endpoint != tc.endpoint {
			t.Errorf("manifest endpoint %q overridden by %q", tc.endpoint, tc.override)
		}
	}
}

func TestListUsesCachedHealth(t *testing.T) {
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer upstream.Close()
	m := NewManager(nil, nil, "")
	m.cache["example.test"] = &ModuleRecord{ID: "example.test", Status: "active", Endpoint: upstream.URL}
	m.List(t.Context())
	if calls.Load() != 0 {
		t.Fatal("List probed upstream")
	}
	m.pollOnce(t.Context())
	if !m.List(t.Context())[0].Healthy || calls.Load() != 1 {
		t.Fatal("health not cached")
	}
}

func TestExternalEndpoints(t *testing.T) {
	manifest := sdk.Manifest{ID: "test.example", Runtime: sdk.RuntimeConfig{Endpoint: "https://valid"}}
	for _, endpoint := range []string{"http://", "http://:8080", "ftp://server", "https://user@host", "/relative"} {
		if _, err := endpointFor(&manifest, endpoint, false); err == nil {
			t.Errorf("accepted %q", endpoint)
		}
	}
	manifest.ID = "core.mail"
	if _, err := endpointFor(&manifest, "", false); err == nil {
		t.Error("accepted reserved name")
	}
}

func TestInitialBuiltinStatus(t *testing.T) {
	fd := newFakeDocker()
	docker := httptest.NewServer(fd.handler())
	defer docker.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	m := NewManager(nil, nil, docker.URL)
	manifest := &sdk.Manifest{ID: "core.sample", Runtime: sdk.RuntimeConfig{Type: "container"}}
	if got := m.initialBuiltinStatus(t.Context(), manifest, down.URL); got != "available" {
		t.Fatal(got)
	}
	fd.mu.Lock()
	fd.containers["sample"] = &fakeContainer{ID: "sample", State: "running", Labels: map[string]string{labelManaged: "true", labelModuleID: manifest.ID}}
	fd.mu.Unlock()
	if got := m.initialBuiltinStatus(t.Context(), manifest, down.URL); got != "active" {
		t.Fatal(got)
	}
}

func TestProxyContentPolicy(t *testing.T) {
	for path, ui := range map[string]bool{"/m/core.sample/ui": true, "/m/core.sample/ui/app.js": true, "/m/core.sample/ui-file": false, "/m/core.sample/attachment": false} {
		resp := &http.Response{Header: http.Header{"Content-Type": {"text/html"}}}
		if err := sanitizeResponse(resp, IsUIPath(path)); err != nil {
			t.Fatal(err)
		}
		policy := resp.Header.Get("Content-Security-Policy")
		if ui && (resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" || !strings.Contains(policy, "frame-ancestors 'self'") || strings.Contains(policy, "sandbox")) || !ui && policy != "sandbox" {
			t.Errorf("%s: %v", path, resp.Header)
		}
	}
}
