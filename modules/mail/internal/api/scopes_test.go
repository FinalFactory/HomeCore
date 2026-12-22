package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/testdb"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestServiceRoutes(t *testing.T) {
	pub, priv := sdk.DeriveTokenKeyPair([]byte("test"))
	s := Server{db: testdb.Pool(t)}
	h := s.Routes(sdk.NewStaticKeyProvider(pub))
	for _, tc := range []struct {
		method, path, scope string
		status              int
	}{
		{"GET", "/healthz", "read", 403},
		{"GET", "/accounts", "read_list", 200},
		{"GET", "/messages", "read_list", 200},
		{"GET", "/search", "read_list", 200},
		{"GET", "/messages/nonexistent", "read_body", 404},
		{"GET", "/messages/nonexistent/attachments/no", "read_attachments", 404},
		{"POST", "/send", "send", 400},
		{"DELETE", "/messages/x", "send", 403},
		{"GET", "/rules", "read_list", 403},
	} {
		for _, scope := range []string{"mail:" + tc.scope, "other:read", "*"} {
			want := 403
			if scope == "mail:"+tc.scope {
				want = tc.status
			}
			token, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: "core.accounting", Audience: "core.mail", API: []string{scope}})
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Header.Set(sdk.HeaderModuleToken, token)
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != want {
				t.Errorf("%s %s with %q: got %d want %d", tc.method, tc.path, scope, w.Code, want)
			}
		}
	}
}

func TestMailReadPreview(t *testing.T) {
	pool := testdb.Pool(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO mail_messages(id,account_id,body_plain,bcc_addrs) VALUES('msg','a','Preview text',ARRAY['secret@example.org'])`); err != nil {
		t.Fatal(err)
	}
	pub, priv := sdk.DeriveTokenKeyPair([]byte("preview"))
	s := Server{db: pool}
	h := s.Routes(sdk.NewStaticKeyProvider(pub))
	for _, tc := range []struct {
		caller, method, path string
		want                 int
	}{
		{"core", "POST", "/assistant/preview/read_message", 200},
		{"core.assistant", "POST", "/assistant/preview/read_message", 403},
		{"core.assistant", "GET", "/messages/msg", 200},
	} {
		token, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: tc.caller, Audience: "core.mail", Subject: "u", API: []string{"mail:read_body"}})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"tool_name":"mail.read_message","user_id":"u","arguments":{"message_id":"msg"}}`))
		r.Header.Set(sdk.HeaderModuleToken, token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		body := w.Body.String()
		if w.Code != tc.want || tc.want == 200 && (!strings.Contains(body, "Preview text") || strings.Contains(body, "secret@example.org")) {
			t.Fatal(tc, w.Code, body)
		}
	}
}
