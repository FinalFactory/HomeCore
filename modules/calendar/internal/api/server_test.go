package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/calendar/internal/ics"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduletest"
	"github.com/jackc/pgx/v5/pgxpool"
)

func request(t *testing.T, h http.Handler, method, path, body string, status int) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	signRequest(r, false)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != status {
		t.Fatalf("%s %s got %d: %s", method, path, w.Code, w.Body)
	}
	return w.Body.String()
}

func TestValidation(t *testing.T) {
	h := Server{}.Routes(sdk.NewStaticKeyProvider(testPub))
	request(t, h, "GET", "/healthz", "", 200)
	request(t, h, "GET", "/events?from=oops", "", 400)
	request(t, h, "GET", "/events?from=2026-02-02&to=2026-02-01", "", 400)
	request(t, h, "POST", "/calendars", `{"name":" "}`, 400)
	request(t, h, "POST", "/events", `{"title":"broken"}`, 400)
	request(t, h, "POST", "/events", `{"title":"x","start_iso":"2026-12-01T10:00:00Z","end_iso":"2026-12-01T09:00:00Z"}`, 400)
	request(t, h, "PATCH", "/events/x", `{"unknown":true}`, 400)
	request(t, h, "PATCH", "/events/x", `{}`, 400)
	request(t, h, "GET", "/search?q=%20", "", 200)
}

func resolution(id, decision, source string) []byte {
	data, _ := sdk.NewEnvelope("event", sdk.SubjectApprovalResolved, source, map[string]string{"approval_id": id, "decision": decision})
	return data
}

func TestApprovalSource(t *testing.T) {
	if approvedID(resolution("test", "approved", "core")) != "test" || approvedID(resolution("test", "rejected", "core")) != "" || approvedID(resolution("test", "approved", "other")) != "" {
		t.Error("wrong approval decision")
	}
}

const sample = `{"title":"Visit","location":"Bonn","description":"Orthodontist","start_iso":"2026-12-01T10:00:00Z","end_iso":"2026-12-01T11:00:00Z"}`

func TestPostgres(t *testing.T) {
	url := os.Getenv("HOMECORE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HOMECORE_TEST_DATABASE_URL to use a test PostgreSQL server")
	}
	ctx := context.Background()
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec("CREATE EXTENSION IF NOT EXISTS pg_trgm")
	exec("CREATE TABLE approvals(id text primary key,status text,action_type text,payload jsonb,module_id text)")
	s := Server{DB: pool}
	for range 2 {
		if err = s.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Routes(sdk.NewStaticKeyProvider(testPub))
	request(t, h, "POST", "/calendars", `{"name":"Family"}`, 201)
	if !strings.Contains(request(t, h, "GET", "/calendars", "", 200), "Family") {
		t.Error("calendar missing")
	}
	var e ics.Event
	if err = json.Unmarshal([]byte(request(t, h, "POST", "/events", sample, 201)), &e); err != nil || e.ID == "" {
		t.Fatal(err)
	}
	exec("INSERT INTO calendar_events(id,calendar_id,title,start_at,end_at) VALUES ('next','default','Coffee',now()+interval '1 hour',now()+interval '2 hours')")
	widget := moduletest.CheckUI(t, "core.calendar", s.Routes)
	if len(widget.Metrics) != 2 || widget.ActionPath != "/m/core.calendar/ui/" || widget.Metrics[1].Value == "0" || widget.Summary == "" {
		t.Fatal(widget)
	}
	exec("DELETE FROM calendar_events WHERE id='next'")
	path := "/events/" + e.ID
	request(t, h, "PATCH", path, `{"end_iso":"2026-12-01T08:00:00Z"}`, 400)
	request(t, h, "PATCH", path, `{"location":"Köln"}`, 200)
	if !strings.Contains(request(t, h, "GET", "/events?from=2026-12-01T10:05:00Z&to=2026-12-02", "", 200), "Köln") || strings.Contains(request(t, h, "GET", "/events?from=2026-12-01T11:00:00Z", "", 200), "Visit") {
		t.Error("range overlap")
	}
	for _, q := range []string{"isit", "K%C3%B6ln", "odont"} {
		var result sdk.SearchResponse
		if json.Unmarshal([]byte(request(t, h, "GET", "/search?q="+q, "", 200)), &result) != nil || len(result.Results) != 1 || result.Results[0].ItemID != e.ID {
			t.Fatalf("bad search for %s", q)
		}
	}
	if !strings.Contains(request(t, h, "GET", "/export.ics", "", 200), "UID:"+e.ID+"@homecore") {
		t.Error("missing ICS")
	}
	request(t, h, "DELETE", path, "", 204)
	request(t, h, "DELETE", path, "", 404)
	exec("INSERT INTO approvals VALUES('a','pending','calendar.create_event',$1,'untrusted')", sample)
	apply := func() {
		if err := s.ApplyApproval(ctx, resolution("a", "approved", "core")); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	if strings.Contains(request(t, h, "GET", "/events", "", 200), "Visit") {
		t.Fatal("created pending event")
	}
	exec("UPDATE approvals SET status='approved'")
	apply()
	if strings.Contains(request(t, h, "GET", "/events", "", 200), "Visit") {
		t.Fatal("untrusted approval")
	}
	exec("UPDATE approvals SET module_id='core.mail'")
	for range 2 {
		if err := s.reconcile(ctx); err != nil {
			t.Fatal(err)
		}
	}
	apply()
	var list struct{ Events []ics.Event }
	if json.Unmarshal([]byte(request(t, h, "GET", "/events", "", 200)), &list) != nil || len(list.Events) != 1 {
		t.Fatalf("events: %v", list)
	}
	request(t, h, "DELETE", "/events/"+list.Events[0].ID, "", 204)
	apply()
	if strings.Contains(request(t, h, "GET", "/events", "", 200), "Visit") {
		t.Error("recreated deleted approval")
	}
}

var testPub, testPriv = sdk.DeriveTokenKeyPair([]byte("test only"))

func signRequest(r *http.Request, admin bool) {
	role := "user"
	if admin {
		role = "admin"
	}
	token, err := sdk.IssueModuleTokenEd25519(testPriv, sdk.ModuleClaims{ModuleID: "core", Audience: "core.calendar", Role: role})
	if err != nil {
		panic(err)
	}
	r.Header.Set(sdk.HeaderModuleToken, token)
	r.Header.Set(sdk.HeaderUserRole, "admin") // Spoofed headers must not elevate a user.
}
