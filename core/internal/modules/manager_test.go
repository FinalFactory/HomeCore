package modules

import (
	"net/http"
	"net/http/httptest"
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
