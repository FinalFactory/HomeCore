package sdk

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestEd25519ModuleTokensAndAudience(t *testing.T) {
	master := make([]byte, 32)
	for i := range master {
		master[i] = byte(i + 7)
	}
	pub, priv := DeriveTokenKeyPair(master)

	tok, err := IssueModuleTokenEd25519(priv, ModuleClaims{
		ModuleID:  "core",
		Audience:  "core.mail",
		Subject:   "user-1",
		Role:      "admin",
		API:       []string{"mail:read_body"},
		ExpiresAt: time.Now().Add(5 * time.Minute).Unix(),
	})
	if err != nil {
		t.Fatalf("issue ed25519 token: %v", err)
	}

	claims, err := VerifyModuleTokenEd25519(pub, tok, "core.mail")
	if err != nil {
		t.Fatalf("verify ed25519 token: %v", err)
	}
	if !claims.IsAdmin() || claims.Subject != "user-1" {
		t.Fatalf("unexpected claims: %+v", claims)
	}

	if _, err := VerifyModuleTokenEd25519(pub, tok, "core.tailscale"); err == nil {
		t.Fatal("expected audience mismatch error")
	}

	// Verify middleware blocks missing token and allows /healthz
	mw := RequireModuleEd25519(NewStaticKeyProvider(pub), "core.mail", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	rec := httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /healthz 200, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	mw.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/messages", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected /messages without token 401, got %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/messages", nil)
	req.Header.Set(HeaderModuleToken, tok)
	mw.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected /messages with valid token 200, got %d", rec.Code)
	}
}

func TestTruncateRunesGermanUmlautAndCleanUTF8(t *testing.T) {
	// 179 ASCII bytes + 2-byte German umlaut 'ä' at byte 180
	s := strings.Repeat("a", 179) + "ä" + "bcdef"
	got := TruncateRunes(s, 180)
	if !utf8.ValidString(got) {
		t.Fatalf("truncated string is invalid UTF-8: %q", got)
	}
	if !strings.HasSuffix(got, "ä…") {
		t.Fatalf("expected umlaut preserved before ellipsis, got suffix %q", got[len(got)-6:])
	}

	cleaned := CleanUTF8("hello\x00world\xff!")
	if strings.ContainsRune(cleaned, 0) || !utf8.ValidString(cleaned) {
		t.Fatalf("CleanUTF8 failed: %q", cleaned)
	}
}

func TestLikePatternAndNatsSubjectMatch(t *testing.T) {
	if got := LikePattern(`100%_holz\test`); got != `%100\%\_holz\\test%` {
		t.Fatalf("unexpected LikePattern: %s", got)
	}
	c := ModuleClaims{Publish: []string{"mail.*", "approvals.>"}}
	if !c.CanPublish("mail.received") || c.CanPublish("mail.a.b") {
		t.Fatal("single-token wildcard '*' must match exactly one token")
	}
	if !c.CanPublish("approvals.created") || !c.CanPublish("approvals.a.b") || c.CanPublish("approvals") {
		t.Fatal("'>' wildcard must match one or more trailing tokens")
	}
}

func TestLoadMasterKeyRejectsPlaceholder(t *testing.T) {
	t.Setenv("HOMECORE_DEV", "")
	t.Setenv("HOMECORE_MASTER_KEY", KnownExampleMasterKey)
	if _, err := LoadMasterKey(); err == nil {
		t.Fatal("expected example placeholder key to be rejected when HOMECORE_DEV != 1")
	}
}
