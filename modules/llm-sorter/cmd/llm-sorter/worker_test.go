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
	h := s.routes()
	for _, tc := range []struct {
		admin bool
		body  string
		code  int
	}{
		{false, `{}`, 403},
		{true, `{"provider":"openai","model":"test"}`, 400},
		{true, `{"provider":"ollama","model":"test","endpoint":"https://external.example.org"}`, 400},
		{true, `{"provider":"openai","model":"test","endpoint":"https://external.example.org","privacy_warning_acknowledged":true}`, 400},
	} {
		r := httptest.NewRequest("PUT", "/config", strings.NewReader(tc.body))
		if tc.admin {
			r.Header.Set(sdk.HeaderUserRole, "admin")
		}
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
	id := uuid.NewString()
	mail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/messages/"+id {
			t.Error(r.URL.Path)
		}
		io.WriteString(w, `{"body_plain":"Full message text"}`)
	}))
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
	s := service{mail: mail.URL, js: js, config: llm.Config{Provider: "ollama", Endpoint: provider.URL, Model: "test"}}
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
		if info.NumAckPending == 0 && info.NumPending == 0 && s.processed.Load() == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job was not acknowledged")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestProposalAndSettings(t *testing.T) {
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
	if _, err = db.Exec(ctx, `CREATE TEMP TABLE sorter_settings(singleton bool PRIMARY KEY,config jsonb);
 CREATE TEMP TABLE mail_messages(id text PRIMARY KEY,labels text[]);
 INSERT INTO mail_messages VALUES('m',ARRAY['personal']);
 CREATE TEMP TABLE approvals(id text PRIMARY KEY,module_id text,title text,description text,action_type text,payload jsonb,status text DEFAULT 'pending')`); err != nil {
		t.Fatal(err)
	}
	s := service{db: db, cloud: "https://api.example.org"}
	for range 2 {
		if err := s.flagForReview(ctx, "m"); err != nil {
			t.Fatal(err)
		}
	}
	var labels []string
	if err := db.QueryRow(ctx, "SELECT labels FROM mail_messages WHERE id='m'").Scan(&labels); err != nil || strings.Join(labels, ",") != "personal,needs-review" {
		t.Fatal(labels, err)
	}
	h := s.routes()
	r := httptest.NewRequest("PUT", "/config", strings.NewReader(`{"provider":"openai","model":"test","privacy_warning_acknowledged":true}`))
	r.Header.Set(sdk.HeaderUserRole, "admin")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var saved llm.Config
	if w.Code != 200 || db.QueryRow(ctx, "SELECT config FROM sorter_settings").Scan(&saved) != nil || saved.Endpoint != s.cloud || !saved.Acknowledged {
		t.Fatal(w.Body)
	}
	proposal := sdk.ApprovalRequestEvent{ApprovalID: "a", ModuleID: "core.llm-sorter", Title: "Test", ActionType: "calendar.create_event", Payload: json.RawMessage(`{"title":"Test"}`)}
	if err = s.saveProposal(ctx, &proposal); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(ctx, "UPDATE approvals SET status='rejected'"); err != nil {
		t.Fatal(err)
	}
	proposal.Title = "Changed"
	if err = s.saveProposal(ctx, &proposal); err != nil {
		t.Fatal(err)
	}
	var status string
	if db.QueryRow(ctx, "SELECT status FROM approvals").Scan(&status) != nil || status != "rejected" || proposal.Title != "Test" {
		t.Fatal("replayed proposal changed")
	}
}
