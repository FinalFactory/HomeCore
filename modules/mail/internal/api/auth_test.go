package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/testdb"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestUnsignedRequest(t *testing.T) {
	s := Server{}
	r := httptest.NewRequest("GET", "/search", nil)
	r.Header.Set("X-HomeCore-User-Role", "admin")
	w := httptest.NewRecorder()
	s.Routes(nil).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestMailAccess(t *testing.T) {
	pool := testdb.Pool(t)
	_, err := pool.Exec(context.Background(), `INSERT INTO mail_messages(id,account_id,body_plain,bcc_addrs,auth_spf,possible_prompt_injection,llm_provider,llm_model,llm_summary,enriched_at)
 VALUES('msg','a','body',ARRAY['private@example.org'],'pass',true,'local','model','summary',NOW())`)
	if err != nil {
		t.Fatal(err)
	}
	pub, priv := sdk.DeriveTokenKeyPair([]byte("test"))
	s := Server{db: pool}
	handler := s.Routes(sdk.NewStaticKeyProvider(pub))
	get := func(caller, path string, status int) string {
		t.Helper()
		token, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: caller, Audience: "core.mail", API: []string{"mail:read_body"}})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set(sdk.HeaderModuleToken, token)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatal(path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	get("core.llm-sorter", "/accounts", 403)
	get("core.llm-sorter", "/messages/msg/attachments/a", 403)
	if body := get("core.llm-sorter", "/messages/msg", 200); !strings.Contains(body, "body_plain") || strings.Contains(body, "private") {
		t.Fatal(body)
	}
	detail := get("core", "/messages/msg", 200)
	for _, want := range []string{`"attachments":[]`, `"is_deleted":false`, `"auth_results":{"spf":"pass"`, `"enrichment":`, `"summary":"summary"`, `"provider":"local"`, `"model":"model"`, "private@example.org"} {
		if !strings.Contains(detail, want) {
			t.Fatal(detail)
		}
	}
	if !strings.Contains(get("core", "/messages", 200), `"possible_prompt_injection":true`) {
		t.Fatal("missing summary flag")
	}
	if !strings.Contains(get("core", "/accounts", 200), `"supports_bcc":true`) {
		t.Fatal("missing Bcc capability")
	}
	if !strings.Contains(get("core", "/search?q=body", 200), "homecore://mail/msg/msg") {
		t.Fatal("bad deep link")
	}
	if strings.Contains(get("core", "/messages?q=%25", 200), `"id":"msg"`) {
		t.Fatal("wildcard not escaped")
	}
}
