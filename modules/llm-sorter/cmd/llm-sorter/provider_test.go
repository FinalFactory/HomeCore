package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

func call(t *testing.T, h http.Handler, method, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	signRequest(r, true)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body)
	}
	return w.Body.String()
}

func TestDiscovery(t *testing.T) {
	t.Setenv("LLM_API_KEY", "")
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			if r.Header.Get("Authorization") != "" {
				t.Error("credential sent to Ollama")
			}
			io.WriteString(w, `{"models":[{"name":"mini:latest","size":42,"details":{"parameter_size":"4B","family":"test"}}]}`)
		case "/v1/models":
			if r.Header.Get("Authorization") != "Bearer saved" {
				t.Error("missing cloud key")
			}
			io.WriteString(w, `{"data":[]}`)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	s := service{config: llm.Config{Provider: "ollama", Endpoint: provider.URL, Model: "mini"}, cloud: provider.URL + "/v1", local: provider.URL, apiKey: "saved"}
	h := s.routes(sdk.NewStaticKeyProvider(testPub))
	for _, route := range []struct{ method, path string }{{"GET", "/models"}, {"POST", "/test-connection"}} {
		r := httptest.NewRequest(route.method, route.path, nil)
		signRequest(r, false)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Errorf("non-admin probe on %s returned %d", route.path, w.Code)
		}
	}
	for _, path := range []string{"/models", "/models?endpoint=" + provider.URL} {
		if !strings.Contains(call(t, h, "GET", path, "", 200), `"parameter_size":"4B"`) {
			t.Fatal("missing model details")
		}
	}
	call(t, h, "GET", "/models?endpoint=https://user@host", "", 400)
	for _, tc := range []struct{ body, want string }{
		{"", `"model_installed":true`},
		{`{"provider":"ollama","model":"missing"}`, `"model_installed":false`},
		{`{"provider":"openai","model":"abc","privacy_warning_acknowledged":true}`, `"ok":true`},
	} {
		body := call(t, h, "POST", "/test-connection", tc.body, 200)
		if !strings.Contains(body, tc.want) || !strings.Contains(body, "latency_ms") {
			t.Error(body)
		}
	}
	call(t, h, "POST", "/test-connection", `{"provider":"openai","endpoint":"https://other.example","model":"test","privacy_warning_acknowledged":true}`, 400)
}

func checkHistory(t *testing.T, ctx context.Context, db *pgxpool.Pool) {
	s := service{db: db}
	if err := s.loadHistory(ctx); err != nil {
		t.Fatal(err)
	}
	for i := range 52 {
		if err := s.recordClassification(ctx, classification{MessageID: fmt.Sprint(i), Category: "other", Suspicious: i == 51, CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM sorter_history").Scan(&count); err != nil || count != 50 {
		t.Fatal(count, err)
	}
	restarted := service{db: db}
	if err := restarted.loadHistory(ctx); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Recent  []classification
		Summary struct{ Total, Suspicious int }
	}
	body := call(t, restarted.routes(sdk.NewStaticKeyProvider(testPub)), "GET", "/activity", "", 200)
	if json.Unmarshal([]byte(body), &res) != nil || len(res.Recent) != 50 || res.Recent[0].MessageID != "51" || res.Recent[49].MessageID != "2" || res.Summary.Total != 50 || res.Summary.Suspicious != 1 {
		t.Fatal(res)
	}
}

func TestPullModel(t *testing.T) {
	var pulledModel string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/pull" {
			w.WriteHeader(404)
			return
		}
		var req struct {
			Model  string `json:"model"`
			Stream bool   `json:"stream"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !req.Stream {
			w.WriteHeader(400)
			return
		}
		pulledModel = req.Model
		w.Header().Set("Content-Type", "application/x-ndjson")
		io.WriteString(w, `{"status":"pulling manifest"}`+"\n")
		io.WriteString(w, `{"status":"pulling layer","total":1000,"completed":500}`+"\n")
		io.WriteString(w, `{"status":"success"}`+"\n")
	}))
	defer provider.Close()

	s := service{baseCtx: t.Context(), config: llm.Config{Provider: "ollama", Endpoint: provider.URL, Model: "qwen3.5:4b"}, local: provider.URL}
	h := s.routes(sdk.NewStaticKeyProvider(testPub))

	// Non-admin must be rejected.
	for _, tc := range []struct{ method, path string }{{"GET", "/models/pull"}, {"POST", "/models/pull"}, {"DELETE", "/models/pull"}} {
		r := httptest.NewRequest(tc.method, tc.path, nil)
		signRequest(r, false)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-admin %s %s returned %d", tc.method, tc.path, w.Code)
		}
	}

	call(t, h, "POST", "/models/pull", `{"endpoint":"`+provider.URL+`","model":"qwen3.5:4b"}`, http.StatusAccepted)

	deadline := time.Now().Add(3 * time.Second)
	var st pullState
	for time.Now().Before(deadline) {
		raw := call(t, h, "GET", "/models/pull", "", http.StatusOK)
		if err := json.Unmarshal([]byte(raw), &st); err != nil {
			t.Fatal(err)
		}
		if !st.Active {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !st.Done || st.Percent != 100 || st.Error != "" || pulledModel != "qwen3.5:4b" {
		t.Fatalf("unexpected final pull state: %+v (pulledModel=%q)", st, pulledModel)
	}
}
