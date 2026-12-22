package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/db"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestForbiddenAndDowngrade(t *testing.T) {
	rec := &modules.ModuleRecord{ID: "core.finance"}
	r := catalog{}
	tool := sdk.AssistantTool{Name: "finance.get_summary", ModuleID: rec.ID, Endpoint: "POST /assistant/execute/get_summary", ParametersSchema: schema(""), ConsentMode: sdk.ConsentForbiddenRaw, RequiredScope: "finance:read_analytics"}
	r.register(rec, tool)
	if len(r) != 0 {
		t.Fatal("registered forbidden raw tool")
	}
	tool.ConsentMode = sdk.ConsentAutoMetadata
	r.register(rec, tool)
	if r[tool.Name].ConsentMode != sdk.ConsentHoldToApprove {
		t.Fatal("financial read bypass")
	}
	tool.Name = "finance.second"
	tool.Endpoint = "POST /assistant/execute/../secrets"
	r.register(rec, tool)
	if len(r) != 1 {
		t.Fatal("registered invalid route")
	}
}

func assistantDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HOMECORE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires HOMECORE_TEST_DATABASE_URL")
	}
	ctx := context.Background()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := "assistant_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err = admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); admin.Close() })
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	pool, err := db.Connect(ctx, dsn+sep+"search_path="+schema+",public")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestConsentLifecycle(t *testing.T) {
	pool := assistantDB(t)
	ctx := t.Context()
	u := &auth.User{ID: "user", Role: "admin"}
	pub, priv := sdk.DeriveTokenKeyPair([]byte("test"))
	var sent atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer key-not-in-response" {
				t.Error("wrong provider key")
			}
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(string(raw), "private snippet") {
				t.Error("metadata leak")
			}
			if strings.Contains(string(raw), "sent-id") {
				io.WriteString(w, `{"choices":[{"message":{"content":"Done"}}]}`)
			} else {
				io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"lookup","function":{"name":"mail__search_messages","arguments":"{}"}},{"id":"send","function":{"name":"mail__send_message","arguments":"{\"account_id\":\"a\",\"to\":[\"b@example.org\"],\"subject\":\"Hi\",\"body\":\"Original\"}"}}]}}]}`)
			}
		case "/assistant/tools":
			io.WriteString(w, `{"tools":[]}`)
		case "/messages", "/send":
			c, err := sdk.VerifyModuleTokenEd25519(pub, r.Header.Get(sdk.HeaderModuleToken), "core.mail")
			if err != nil || c.Subject != u.ID || c.ModuleID != "core.assistant" || c.ExpiresAt-c.IssuedAt != 60 {
				t.Error("invalid assistant token")
				return
			}
			if r.URL.Path == "/messages" {
				if !c.HasAPI("mail:read_list") {
					t.Error("wrong scope")
				}
				io.WriteString(w, `{"messages":[{"id":"a","subject":"Hello","snippet":"private snippet"}]}`)
				return
			}
			sent.Add(1)
			var body object
			if !c.HasAPI("mail:send") || json.NewDecoder(r.Body).Decode(&body) != nil || body["body_plain"] != "Edited" {
				t.Error("invalid send", body)
			}
			io.WriteString(w, `{"id":"sent-id"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mock.Close()
	yaml, err := os.ReadFile("../../../modules/mail/module.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES('user','test','test','unused')`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO modules(id,name,version,manifest_yaml,status,endpoint) VALUES('core.mail','mail','1',$1,'active',$2)`, string(yaml), mock.URL); err != nil {
		t.Fatal(err)
	}
	manager := modules.NewManager(pool, priv, "")
	if err = manager.ReloadCache(ctx); err != nil {
		t.Fatal(err)
	}
	v, _ := vault.New(make([]byte, 32))
	s := New(pool, v, manager, nil)
	key := "key-not-in-response"
	base := mock.URL
	provider := "openai_compat"
	model := "test"
	settings, err := s.UpdateSettings(ctx, SettingsUpdate{Provider: &provider, Model: &model, BaseURL: &base, Keys: map[string]*string{provider: &key}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(settings)
	if strings.Contains(string(raw), key) || !settings.Configured[provider] {
		t.Fatal("key exposure or key missing")
	}
	var ciphertext string
	if err = pool.QueryRow(ctx, `SELECT ciphertext FROM secrets WHERE scope='core.assistant' AND name='openai_compat_api_key'`).Scan(&ciphertext); err != nil || strings.Contains(ciphertext, key) {
		t.Fatal("vault failure", err)
	}
	start := func() (Conversation, Consent) {
		t.Helper()
		c, err := s.Create(ctx, u, CreateRequest{})
		if err != nil {
			t.Fatal(err)
		}
		c, err = s.Send(ctx, u, c.ID, "Send an email")
		if err != nil || len(c.Consents) != 1 || c.Pending != 1 {
			t.Fatal("send", err, c)
		}
		return c, c.Consents[0]
	}
	c, row := start()
	call := Call{row.CallID, row.ToolName, row.Args}
	if err = s.execute(ctx, u, &c, s.discover(ctx, u)[row.ToolName], call, row.ID, false); !errors.Is(err, ErrForbidden) {
		t.Fatal("pending executed", err)
	}
	if _, err = s.ApproveConsent(ctx, &auth.User{ID: "other"}, row.ID, row.SHA, nil); !errors.Is(err, ErrForbidden) {
		t.Fatal("wrong user", err)
	}
	if _, err = s.ApproveConsent(ctx, u, row.ID, strings.Repeat("0", 64), nil); !errors.Is(err, ErrForbidden) {
		t.Fatal("wrong hash", err)
	}
	if _, err = s.ApproveConsent(ctx, u, row.ID, row.SHA, object{"bcc": []any{"extra@example.org"}}); !errors.Is(err, ErrForbidden) {
		t.Fatal("field injection", err)
	}
	if _, err = pool.Exec(ctx, "UPDATE assistant_tool_consents SET expires_at=now()-interval '1 second' WHERE id=$1", row.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ApproveConsent(ctx, u, row.ID, row.SHA, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("expired", err)
	}
	_, row = start()
	denied, err := s.DenyConsent(ctx, u, row.ID)
	if err != nil || denied.Consents[0].Status != "denied" || sent.Load() != 0 {
		t.Fatal("denied", err)
	}
	c, row = start()
	results := make(chan error, 2)
	for range 2 {
		go func() { _, err := s.ApproveConsent(ctx, u, row.ID, row.SHA, object{"body": "Edited"}); results <- err }()
	}
	a, b := <-results, <-results
	if (a == nil) == (b == nil) || sent.Load() != 1 {
		t.Fatal("double approval", a, b, sent.Load())
	}
	if _, err = s.ApproveConsent(ctx, u, row.ID, row.SHA, nil); !errors.Is(err, ErrConflict) {
		t.Fatal("replay", err)
	}
	got, err := s.Get(ctx, u, c.ID)
	if err != nil {
		t.Fatal(err)
	}
	approved := got.Consents[0]
	if approved.Args["body"] != "Edited" || approved.SHA == row.SHA || approved.SHA != digest(approved.Args, approved.Preview) || got.Messages[len(got.Messages)-1].Content != "Done" {
		t.Fatal("edit or resume failed", got)
	}
	yes := true
	if _, err = s.UpdateSettings(ctx, SettingsUpdate{RequireApproval: &yes}); err != nil {
		t.Fatal(err)
	}
	_, row = start()
	if row.ToolName != "mail.search_messages" {
		t.Fatal("metadata approval bypass")
	}
	if err = s.Delete(ctx, u, row.ConversationID); err != nil {
		t.Fatal(err)
	}
}

func TestPseudonymizedDiscovery(t *testing.T) {
	pool := assistantDB(t)
	ctx := t.Context()
	u := &auth.User{ID: "owner", Role: "admin"}
	pub, priv := sdk.DeriveTokenKeyPair([]byte("discovery"))
	var executed atomic.Int32
	var changed atomic.Bool
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			data, _ := io.ReadAll(r.Body)
			if strings.Contains(string(data), "map-secret") || strings.Contains(string(data), "pseudonyms/resolve") {
				t.Error("map metadata sent to LLM")
			}
			if strings.Contains(string(data), "VENDOR_0019") {
				io.WriteString(w, `{"choices":[{"message":{"content":"Audit done"}}]}`)
			} else {
				io.WriteString(w, `{"choices":[{"message":{"tool_calls":[{"id":"audit","function":{"name":"accounting__get_audit_bundle","arguments":"{}"}}]}}]}`)
			}
			return
		}
		c, err := sdk.VerifyModuleTokenEd25519(pub, r.Header.Get(sdk.HeaderModuleToken), "core.accounting")
		if err != nil || c.Subject != u.ID {
			t.Error("invalid token")
			return
		}
		switch r.URL.Path {
		case "/assistant/tools":
			if c.ModuleID != "core" {
				t.Error("discovery with execution token")
			}
			json.NewEncoder(w).Encode(sdk.AssistantToolsResponse{Tools: []sdk.AssistantTool{{
				ModuleID: "core.accounting", Name: "accounting.get_audit_bundle", RequiredScope: "accounting:read_pseudonymized", ParametersSchema: schema(""), ConsentMode: sdk.ConsentHoldToApprove, RiskLevel: "read_sensitive", Endpoint: "POST /assistant/execute/get_audit_bundle", PreviewEndpoint: "POST /assistant/preview/get_audit_bundle",
			}}})
		case "/assistant/preview/get_audit_bundle":
			if c.ModuleID != "core" {
				t.Error("preview with execution token")
			}
			vendor := "VENDOR_0019"
			if changed.Load() {
				vendor = "VENDOR_0020"
			}
			json.NewEncoder(w).Encode(sdk.ToolPreviewResponse{PrivacyMode: "pseudonymized", PrivacyBadge: "Referenz-zensiert", SummaryText: "Audit", PreviewPayload: object{"vendor": vendor}})
		case "/assistant/execute/get_audit_bundle":
			executed.Add(1)
			var req sdk.ToolExecuteRequest
			if c.ModuleID != "core.assistant" || !c.HasAPI("accounting:read_pseudonymized") || json.NewDecoder(r.Body).Decode(&req) != nil || req.ConsentID == "" || req.UserID != u.ID {
				t.Error("bad execute request")
			}
			json.NewEncoder(w).Encode(sdk.ToolExecuteResponse{Result: object{"vendor": "VENDOR_0019"}, RedactionMapRef: "map-secret", RehydrationEndpoint: "/m/core.accounting/pseudonyms/resolve"})
		default:
			t.Error("unexpected request", r.URL.Path)
		}
	}))
	defer mock.Close()
	yaml, err := os.ReadFile("../../../modules/mail/module.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO users(id,username,display_name,password_hash) VALUES('owner','test','test','unused')`); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Exec(ctx, `INSERT INTO modules(id,name,version,manifest_yaml,status,endpoint) VALUES('core.accounting','accounting','1',$1,'active',$2)`, strings.ReplaceAll(string(yaml), "core.mail", "core.accounting"), mock.URL); err != nil {
		t.Fatal(err)
	}
	manager := modules.NewManager(pool, priv, "")
	if err = manager.ReloadCache(ctx); err != nil {
		t.Fatal(err)
	}
	s := New(pool, nil, manager, nil)
	base, provider, model := mock.URL, "openai_compat", "test"
	if _, err = s.UpdateSettings(ctx, SettingsUpdate{Provider: &provider, Model: &model, BaseURL: &base}); err != nil {
		t.Fatal(err)
	}
	c, err := s.Create(ctx, u, CreateRequest{})
	if err != nil {
		t.Fatal(err)
	}
	c, err = s.Send(ctx, u, c.ID, "audit")
	if err != nil || c.Pending != 1 || executed.Load() != 0 {
		t.Fatal(c, err)
	}
	card := c.Consents[0]
	changed.Store(true)
	if _, err = s.ApproveConsent(ctx, u, card.ID, card.SHA, nil); !errors.Is(err, ErrConflict) || executed.Load() != 0 {
		t.Fatal("preview drift accepted", err)
	}
	changed.Store(false)
	c, err = s.ApproveConsent(ctx, u, card.ID, card.SHA, nil)
	if err != nil || executed.Load() != 1 || c.Consents[0].Ref != "map-secret" || c.Messages[len(c.Messages)-1].Content != "Audit done" {
		t.Fatal(c, err)
	}
}
