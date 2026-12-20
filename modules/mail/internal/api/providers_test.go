package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/testdb"
	sdk "github.com/homecore/homecore/sdk/go"
)

func testServer(t *testing.T) (*Server, func(string, string, any, int) *httptest.ResponseRecorder) {
	t.Helper()
	pool := testdb.Pool(t)
	box, err := crypto.NewBox([]byte("0123456789abcdef0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	pub, priv := sdk.DeriveTokenKeyPair([]byte("provider-test"))
	s := &Server{db: pool, box: box}
	handler := s.Routes(sdk.NewStaticKeyProvider(pub))

	return s, func(method, path string, body any, wantStatus int) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		tok, err := sdk.IssueModuleTokenEd25519(priv, sdk.ModuleClaims{ModuleID: "core", Audience: "core.mail"})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set(sdk.HeaderModuleToken, tok)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		if w.Code != wantStatus {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, wantStatus, w.Body.String())
		}
		return w
	}
}

func TestMailProvidersAndTemplateAccounts(t *testing.T) {
	_, request := testServer(t)
	call := func(method, path string, body any, status int) []byte {
		t.Helper()
		return request(method, path, body, status).Body.Bytes()
	}

	// Built-in Gmail provider is seeded automatically.
	var listResp struct {
		Providers []providerDTO `json:"providers"`
	}
	if err := json.Unmarshal(call(http.MethodGet, "/providers", nil, http.StatusOK), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Providers) != 1 || listResp.Providers[0].ID != "gmail" || !listResp.Providers[0].Builtin {
		t.Fatalf("unexpected seeded providers: %+v", listResp.Providers)
	}

	// Built-in provider cannot be deleted.
	call(http.MethodDelete, "/providers/gmail", nil, http.StatusBadRequest)

	// Create a custom mailserver provider template.
	var created providerDTO
	raw := call(http.MethodPost, "/providers", map[string]any{
		"name":              "Home Mailserver",
		"imap_host":         "mail.example.org",
		"imap_port":         993,
		"smtp_host":         "smtp.example.org",
		"smtp_port":         587,
		"default_sync_mode": "two_way_keep_archive",
		"username_mode":     "local_part",
		"auth_hint":         "Use mailbox password",
	}, http.StatusCreated)
	if err := json.Unmarshal(raw, &created); err != nil {
		t.Fatal(err)
	}
	if created.ID == "" || created.Builtin || created.SMTPPort != 587 || created.UsernameMode != "local_part" {
		t.Fatalf("unexpected created provider: %+v", created)
	}

	// Duplicate name (case-insensitive) is rejected with 409.
	call(http.MethodPost, "/providers", map[string]any{
		"name":      "home mailserver",
		"imap_host": "mail.other.example",
		"smtp_host": "smtp.other.example",
	}, http.StatusConflict)

	// Create an account referencing only provider_id + email + password (no host/port needed).
	call(http.MethodPost, "/accounts", map[string]any{
		"provider_id":   created.ID,
		"email_address": "shop@example.org",
		"password":      "s3cret-pass",
		"label":         "Shop",
		"color":         "#10b981",
	}, http.StatusCreated)

	var accResp struct {
		Accounts []accountDTO `json:"accounts"`
	}
	if err := json.Unmarshal(call(http.MethodGet, "/accounts", nil, http.StatusOK), &accResp); err != nil {
		t.Fatal(err)
	}
	var shop *accountDTO
	for i := range accResp.Accounts {
		if accResp.Accounts[i].EmailAddress == "shop@example.org" {
			shop = &accResp.Accounts[i]
			break
		}
	}
	if shop == nil {
		t.Fatal("created account not found")
	}
	if shop.IMAPHost != "mail.example.org" || shop.SMTPHost != "smtp.example.org" || shop.SMTPPort != 587 || shop.SyncMode != "two_way_keep_archive" || shop.Username != "shop" || shop.Provider != "Home Mailserver" || shop.ProviderID == nil || *shop.ProviderID != created.ID {
		t.Fatalf("account did not inherit provider template: %+v", shop)
	}

	// Manual username mode requires explicit username.
	var manualProv providerDTO
	raw = call(http.MethodPost, "/providers", map[string]any{
		"name":          "Legacy ISP",
		"imap_host":     "imap.isp.example",
		"smtp_host":     "smtp.isp.example",
		"username_mode": "manual",
	}, http.StatusCreated)
	_ = json.Unmarshal(raw, &manualProv)
	call(http.MethodPost, "/accounts", map[string]any{
		"provider_id":   manualProv.ID,
		"email_address": "user@isp.example",
		"password":      "pw",
	}, http.StatusBadRequest)
	call(http.MethodPost, "/accounts", map[string]any{
		"provider_id":   manualProv.ID,
		"email_address": "user@isp.example",
		"username":      "cust-4242",
		"password":      "pw",
	}, http.StatusCreated)

	// Editing the provider cascades host/port/sync_mode/name changes to linked accounts.
	call(http.MethodPut, "/providers/"+created.ID, map[string]any{
		"name":              "Home Mailserver v2",
		"imap_host":         "mail2.example.org",
		"imap_port":         993,
		"smtp_host":         "mail2.example.org",
		"smtp_port":         465,
		"default_sync_mode": "pull_only",
		"username_mode":     "email",
		"auth_hint":         "Updated host",
	}, http.StatusOK)

	accResp.Accounts = nil
	if err := json.Unmarshal(call(http.MethodGet, "/accounts", nil, http.StatusOK), &accResp); err != nil {
		t.Fatal(err)
	}
	for i := range accResp.Accounts {
		if accResp.Accounts[i].EmailAddress == "shop@example.org" {
			a := accResp.Accounts[i]
			if a.IMAPHost != "mail2.example.org" || a.SMTPHost != "mail2.example.org" || a.SMTPPort != 465 || a.SyncMode != "pull_only" || a.Provider != "Home Mailserver v2" {
				t.Fatalf("provider edit did not cascade to linked account: %+v", a)
			}
		}
	}

	// Deleting a custom provider succeeds and preserves the linked account safely.
	call(http.MethodDelete, "/providers/"+created.ID, nil, http.StatusOK)
	accResp.Accounts = nil
	if err := json.Unmarshal(call(http.MethodGet, "/accounts", nil, http.StatusOK), &accResp); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range accResp.Accounts {
		if a.EmailAddress == "shop@example.org" {
			found = true
			if a.ProviderID != nil || a.IMAPHost != "mail2.example.org" {
				t.Fatalf("account not detached cleanly after provider delete: %+v", a)
			}
		}
	}
	if !found {
		t.Fatal("linked account unexpectedly deleted when provider was deleted")
	}
}
