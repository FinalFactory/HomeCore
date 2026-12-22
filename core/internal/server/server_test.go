package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/homecore/homecore/core/internal/bus"
	"github.com/homecore/homecore/core/internal/config"
	"github.com/homecore/homecore/core/internal/db"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/skins"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestApprovalSource(t *testing.T) {
	raw, _ := sdk.NewEnvelope("event", sdk.SubjectApprovalCreated, "core.mail", sdk.ApprovalRequestEvent{ApprovalID: "one", ModuleID: "core.calendar", Title: "Test", ActionType: "test"})
	if _, err := decodeApproval(raw); err == nil {
		t.Fatal("accepted mismatched source")
	}
}

// Run against a disposable Postgres database with HOMECORE_TEST_DATABASE_URL.
func TestSkinAPIAndApprovals(t *testing.T) {
	url := os.Getenv("HOMECORE_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("requires HOMECORE_TEST_DATABASE_URL")
	}
	ctx, cancel := context.WithCancel(t.Context())
	pool, err := db.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	defer cancel()
	b, err := bus.StartEmbedded("127.0.0.1", -1, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	s := New(config.Config{SkinsDir: "../../../skins"}, pool, nil, b, modules.NewManager(pool, nil, ""))
	if err = s.Start(ctx); err != nil {
		t.Fatal(err)
	}
	h := s.Routes()
	name := uuid.NewString()
	u, err := s.authSvc.CreateUser(ctx, name, name, "test-password", "admin")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM users WHERE id=$1", u.ID)
	token, _, err := s.authSvc.Authenticate(ctx, name, "test-password", "test")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %d: %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	call("DELETE", "/api/modules/core.accounting/container?purge_data=true", "", 409)
	call("GET", "/api/assistant/settings", "", 200)
	rawChat := call("POST", "/api/assistant/conversations", `{"title":"Test"}`, 200)
	var chat struct{ ID string }
	if err = json.Unmarshal([]byte(rawChat), &chat); err != nil || chat.ID == "" {
		t.Fatal("missing chat", err)
	}
	chatPath := "/api/assistant/conversations/" + chat.ID
	call("GET", chatPath, "", 200)
	call("DELETE", chatPath, "", 200)
	call("GET", chatPath, "", 404)
	call("GET", "/api/skins", "", 200)
	raw, err := os.ReadFile("../../../skins/forest-dusk/skin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	id := "test." + name
	data := strings.Replace(string(raw), skins.DefaultID, id, 1)
	call("POST", "/api/skins", data, 201)
	defer pool.Exec(ctx, "DELETE FROM skins WHERE id=$1", id)
	defer pool.Exec(ctx, "DELETE FROM user_preferences WHERE user_id=$1", u.ID)
	call("POST", "/api/skins", data, 409)
	call("PUT", "/api/skins/active", `{"skin_id":"`+id+`","scheme":"light"}`, 200)
	call("PUT", "/api/skins/active", `{"skin_id":"core.classic-split","scheme":"light"}`, 400)
	var manifest struct {
		Skin   sdk.SkinManifest `json:"active_skin"`
		Scheme string           `json:"active_scheme"`
	}
	body := call("GET", "/api/ui/manifest", "", 200)
	if json.Unmarshal([]byte(body), &manifest) != nil || manifest.Skin.ID != id || manifest.Scheme != "light" {
		t.Fatal(body)
	}
	if other, scheme, err := s.skinMgr.Active(ctx, "someone-else"); err != nil || other.ID != skins.DefaultID || scheme != "dark" {
		t.Fatal("preference leaked")
	}
	event, _ := sdk.NewEnvelope(name, sdk.SubjectApprovalCreated, "core.calendar", sdk.ApprovalRequestEvent{ApprovalID: name, ModuleID: "core.calendar", Title: "Test", ActionType: "add"})
	if _, err = b.JS.Publish(sdk.SubjectApprovalCreated, event); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM approvals WHERE id=$1", name)
	deadline := time.Now().Add(4 * time.Second)
	for !strings.Contains(call("GET", "/api/approvals", "", 200), name) {
		if time.Now().After(deadline) {
			t.Fatal("approval missing")
		}
		time.Sleep(20 * time.Millisecond)
	}
	call("POST", "/api/approvals/"+name+"/resolve", `{"decision":"approved"}`, 200)
	call("POST", "/api/approvals/"+name+"/resolve", `{"decision":"rejected"}`, 409)

	// The durable consumer processes the replay before the fresh event. Only
	// the latter may surface as a new approval on the authenticated socket.
	srv := httptest.NewServer(h)
	defer srv.Close()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws", http.Header{"Authorization": {"Bearer " + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	next := uuid.NewString()
	fresh, _ := sdk.NewEnvelope(next, sdk.SubjectApprovalCreated, "core.calendar", sdk.ApprovalRequestEvent{ApprovalID: next, ModuleID: "core.calendar", Title: "Next", ActionType: "add"})
	defer pool.Exec(ctx, "DELETE FROM approvals WHERE id=$1", next)
	for _, raw := range [][]byte{event, fresh} {
		if _, err = b.JS.Publish(sdk.SubjectApprovalCreated, raw); err != nil {
			t.Fatal(err)
		}
	}
	if err = conn.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	for {
		var frame struct {
			Event string
			Data  sdk.Envelope
		}
		if err = conn.ReadJSON(&frame); err != nil {
			t.Fatal(err)
		}
		if frame.Event == sdk.SubjectApprovalCreated {
			if frame.Data.ID != next {
				t.Fatalf("resolved approval replayed: %s", frame.Data.ID)
			}
			break
		}
	}
}
