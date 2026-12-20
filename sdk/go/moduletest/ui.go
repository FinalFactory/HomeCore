// Package moduletest checks a module's HTTP contract with real signed requests.
package moduletest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func CheckUI(t *testing.T, id string, routes func(*sdk.PublicKeyProvider) http.Handler) sdk.ModuleWidget {
	t.Helper()
	pub, priv := sdk.DeriveTokenKeyPair([]byte("module UI test"))
	token, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: "core", Audience: id, Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	h := routes(sdk.NewStaticKeyProvider(pub))
	var widget sdk.ModuleWidget
	for path, kind := range map[string]string{"/ui/": "text/html", "/ui/?view=settings": "text/html", "/ui/app.js": "javascript", "/ui/skin.js": "javascript", "/widget": "application/json"} {
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("unsigned %s: %d", path, w.Code)
		}
		r.Header.Set(sdk.HeaderModuleToken, token)
		w = httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Type"), kind) || w.Body.Len() == 0 {
			t.Fatalf("%s: %d %v", path, w.Code, w.Header())
		}
		if path == "/widget" && (json.Unmarshal(w.Body.Bytes(), &widget) != nil || widget.ModuleID != id || widget.Title == "" || widget.Status == "" || widget.UpdatedAt.IsZero()) {
			t.Fatal(w.Body)
		}
	}
	return widget
}
