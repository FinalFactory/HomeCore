package api

import (
	"net/http/httptest"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func TestServiceRoutes(t *testing.T) {
	pub, priv := sdk.DeriveTokenKeyPair([]byte("test"))
	s := Server{}
	h := s.Routes(sdk.NewStaticKeyProvider(pub))
	for _, tc := range []struct {
		method, path, scope string
		status              int
	}{
		{"GET", "/healthz", "read", 403},
		{"GET", "/search", "read", 200},
		{"GET", "/events?from=oops", "read", 400},
		{"POST", "/events", "write", 400},
		{"PUT", "/events/x", "write", 400},
		{"PATCH", "/events/x", "write", 400},
		{"DELETE", "/events/x", "write", 403},
		{"POST", "/calendars", "write", 403},
	} {
		for _, scope := range []string{"calendar:" + tc.scope, "other:read", "*"} {
			want := 403
			if scope == "calendar:"+tc.scope {
				want = tc.status
			}
			token, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: "core.accounting", Audience: "core.calendar", API: []string{scope}})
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
