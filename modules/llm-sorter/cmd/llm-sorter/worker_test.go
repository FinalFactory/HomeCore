package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
)

func TestSettingsBoundary(t *testing.T) {
	s := service{local: "http://ollama:11434", cloud: "https://api.example.org"}
	h := s.routes(sdk.NewStaticKeyProvider(testPub))
	for _, tc := range []struct {
		admin bool
		body  string
		code  int
	}{
		{false, `{}`, 403},
		{true, `{"provider":"openai","model":"test"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"https://external.example.org?"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"https://host#fragment"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"http://user@host"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"file:///tmp/"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"http://:11434"}`, 400},
		{true, `{"provider":"openai","model":"test","endpoint":"https://external.example.org","privacy_warning_acknowledged":true}`, 400},
	} {
		r := httptest.NewRequest("PUT", "/config", strings.NewReader(tc.body))
		signRequest(r, tc.admin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatal(w.Code)
		}
	}
}

func TestJetStreamRedelivery(t *testing.T) {
	srv, err := server.NewServer(&server.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	go srv.Start()
	defer srv.Shutdown()
	if !srv.ReadyForConnections(5 * time.Second) {
		t.Fatal("NATS startup")
	}
	nc, err := nats.Connect(srv.ClientURL())
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: sdk.StreamName, Subjects: []string{"mail.>", "approvals.>"}}); err != nil {
		t.Fatal(err)
	}
	if _, err = js.AddConsumer(sdk.StreamName, &nats.ConsumerConfig{Durable: "llm-sorter", FilterSubject: sdk.SubjectMailReceived, AckPolicy: nats.AckExplicitPolicy, AckWait: 3 * time.Minute, MaxDeliver: -1}); err != nil {
		t.Fatal(err)
	}
	if _, err = js.Publish(sdk.SubjectMailReceived, []byte("malformed")); err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
	core := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/api/internal/service-token" || r.Header.Get("Authorization") != "Bearer test" {
			t.Error("wrong service auth")
		}
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["audience"] != "core.mail" || body["module_id"] != "core.llm-sorter" {
			t.Error("wrong token request")
		}
		token, _ := sdk.IssueModuleTokenEd25519(testPriv, sdk.ModuleClaims{ModuleID: "core.llm-sorter", Audience: "core.mail"})
		json.NewEncoder(w).Encode(map[string]string{"token": token})
	}))
	defer core.Close()
	mail := httptest.NewServer(sdk.RequireModuleEd25519(sdk.NewStaticKeyProvider(testPub), "core.mail", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/messages/"+id {
			t.Error(r.URL.Path)
		}
		io.WriteString(w, `{"body_plain":"Full message text"}`)
	})))
	defer mail.Close()
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(503)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(raw), "Full message text") {
			t.Error("body missing")
		}
		io.WriteString(w, `{"message":{"content":"{\"category\":\"other\",\"labels\":[],\"summary\":\"ok\",\"possible_prompt_injection\":false,\"extracted\":{\"appointment\":null,\"carrier\":null,\"tracking_number\":null,\"invoice_amount\":null}}"}}`)
	}))
	defer provider.Close()
	s := service{core: core.URL, secret: "test", mail: mail.URL, js: js, config: llm.Config{Provider: "ollama", Endpoint: provider.URL, Model: "test"}}
	backfill, _ := sdk.NewEnvelope("id", sdk.SubjectMailReceived, "core.mail", sdk.MailReceivedEvent{MessageID: id, Backfill: true})
	if err := s.process(context.Background(), backfill); err != nil || calls.Load() != 0 {
		t.Fatal("classified backfill")
	}
	input, _ := sdk.NewEnvelope("id", sdk.SubjectMailReceived, "core.mail", sdk.MailReceivedEvent{MessageID: id})
	if _, err = js.Publish(sdk.SubjectMailReceived, input); err != nil {
		t.Fatal(err)
	}
	sub, err := nc.SubscribeSync(sdk.SubjectMailEnriched)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.consume(ctx)
	msg, err := sub.NextMsg(15 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var env sdk.Envelope
	if json.Unmarshal(msg.Data, &env) != nil || env.Source != "core.llm-sorter" || !strings.Contains(string(env.Payload), id) || calls.Load() != 2 || s.retries.Load() != 1 {
		t.Fatal("failed to drain durable queue")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		info, err := js.ConsumerInfo(sdk.StreamName, "llm-sorter")
		if err != nil {
			t.Fatal(err)
		}
		if info.Config.MaxDeliver == 10 && info.NumAckPending == 0 && info.NumPending == 0 && s.processed.Load() == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job was not acknowledged")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestSettingsPersistence(t *testing.T) {
	t.Setenv("LLM_API_KEY", "")
	url := os.Getenv("HOMECORE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HOMECORE_TEST_DATABASE_URL to use a test PostgreSQL server")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 1
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(ctx, `CREATE TEMP TABLE sorter_settings(singleton bool PRIMARY KEY,config jsonb)`); err != nil {
		t.Fatal(err)
	}
	s := service{db: db, secret: "test-secret", cloud: "https://api.example.org"}
	h := s.routes(sdk.NewStaticKeyProvider(testPub))
	r := httptest.NewRequest("PUT", "/config", strings.NewReader(`{"provider":"openai","model":"test","api_key":"test-key","privacy_warning_acknowledged":true}`))
	signRequest(r, true)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var saved settings
	if w.Code != 200 || db.QueryRow(ctx, "SELECT config FROM sorter_settings").Scan(&saved) != nil || saved.Endpoint != s.cloud || !saved.Acknowledged || strings.Contains(w.Body.String(), "test-key") || s.client().APIKey != "test-key" {
		t.Fatal(w.Body)
	}
	box, err := s.keyBox()
	if err != nil {
		t.Fatal(err)
	}
	key, err := box.Open(nil, nil, saved.SealedKey, []byte(s.cloud))
	if err != nil || string(key) != "test-key" {
		t.Fatal("failed to restore provider key")
	}
	if _, err := box.Open(nil, nil, saved.SealedKey, []byte("https://other.example")); err == nil {
		t.Fatal("key not scoped to provider")
	}
	changed := service{db: db, secret: s.secret, cloud: "https://other.example", local: "http://ollama:11434"}
	if err := changed.loadSettings(ctx); err != nil || changed.apiKey != "" || changed.config.Provider != "ollama" {
		t.Fatal(err)
	}
	var hasKey bool
	if err := db.QueryRow(ctx, "SELECT config ? 'sealed_key' FROM sorter_settings").Scan(&hasKey); err != nil || hasKey {
		t.Fatal("retained key after destination change", err)
	}
	r = httptest.NewRequest("PUT", "/config", strings.NewReader(`{"provider":"ollama","model":"qwen3.5:4b","endpoint":"http://192.168.1.10:11434"}`))
	signRequest(r, true)
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || s.client().Config.Endpoint != "http://192.168.1.10:11434" {
		t.Fatal(w.Code, w.Body)
	}
	// Run the actual history migration in the connection's temporary schema.
	if _, err := db.Exec(ctx, `SET search_path TO pg_temp`); err != nil {
		t.Fatal(err)
	}
	t.Run("History", func(t *testing.T) { checkHistory(t, ctx, db) })
}

var testPub, testPriv = sdk.DeriveTokenKeyPair([]byte("test only"))

func signRequest(r *http.Request, admin bool) {
	role := "user"
	if admin {
		role = "admin"
	}
	token, err := sdk.IssueModuleTokenEd25519(testPriv, sdk.ModuleClaims{ModuleID: "core", Audience: "core.llm-sorter", Role: role})
	if err != nil {
		panic(err)
	}
	r.Header.Set(sdk.HeaderModuleToken, token)
	r.Header.Set(sdk.HeaderUserRole, "admin") // Spoofed headers must not elevate a user.
}
