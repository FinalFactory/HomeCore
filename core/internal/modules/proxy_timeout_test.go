package modules

import (
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
)

func TestProxyTransportAllowsLongLLMResponsesAndReportsTimeout(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(nil, priv, "")

	tr, ok := mgr.proxyTransport.(*http.Transport)
	if !ok || tr.ResponseHeaderTimeout < 2*time.Minute {
		t.Fatalf("expected proxyTransport ResponseHeaderTimeout >= 2m for local LLM/sync calls, got %+v", mgr.proxyTransport)
	}

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(150 * time.Millisecond):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case <-r.Context().Done():
		}
	}))
	defer slow.Close()

	mgr.cache["core.llm-sorter"] = &ModuleRecord{
		ID:       "core.llm-sorter",
		Status:   "active",
		Endpoint: slow.URL,
	}

	// Simulate an exceeded response header timeout and verify 504 with clear message.
	mgr.proxyTransport = &http.Transport{ResponseHeaderTimeout: 30 * time.Millisecond}
	req := httptest.NewRequest(http.MethodPost, "/m/core.llm-sorter/classify", strings.NewReader(`{}`))
	req = req.WithContext(auth.ContextWithUser(req.Context(), &auth.User{ID: "u1", Role: "admin"}))
	rec := httptest.NewRecorder()
	mgr.ProxyHandler().ServeHTTP(rec, req)
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), "timed out") {
		t.Fatalf("expected 504 timeout error, got %d: %s", rec.Code, rec.Body.String())
	}
}
