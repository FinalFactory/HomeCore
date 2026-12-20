package auth

import (
	"net/http/httptest"
	"testing"
)

func TestDeriveUsernameFromDisplayName(t *testing.T) {
	cases := map[string]string{
		"Florian":          "florian",
		"Florian Schmidt":  "florian-schmidt",
		"Müller & Co.":     "mueller-co",
		"  Anna_Maria  ":   "anna-maria",
		"!!!":              "admin",
	}
	for in, want := range cases {
		if got := DeriveUsernameFromDisplayName(in); got != want {
			t.Errorf("DeriveUsernameFromDisplayName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPasskeyOnlyUserRejectsEmptyPassword(t *testing.T) {
	if VerifyPassword("", "") {
		t.Fatal("empty password matched empty hash")
	}
	if VerifyPassword("anything", "") {
		t.Fatal("password matched empty hash")
	}
}

func TestChallengeStoreSingleUse(t *testing.T) {
	store := NewChallengeStore()
	id, err := store.Put(ceremonyEntry{kind: "setup", username: "florian"})
	if err != nil || id == "" {
		t.Fatalf("Put failed: %v", err)
	}
	if _, ok := store.Take(id, "login"); ok {
		t.Fatal("accepted wrong ceremony kind")
	}
	if _, ok := store.Take(id, "setup"); ok {
		t.Fatal("challenge was not consumed after wrong kind attempt")
	}
	id2, _ := store.Put(ceremonyEntry{kind: "login"})
	if _, ok := store.Take(id2, "login"); !ok {
		t.Fatal("expected valid challenge")
	}
	if _, ok := store.Take(id2, "login"); ok {
		t.Fatal("challenge allowed replay")
	}
}

func TestWebAuthnConfigForRequest(t *testing.T) {
	req := httptest.NewRequest("POST", "https://core.pfotenballen.de/api/auth/passkey/setup/begin", nil)
	req.Host = "core.pfotenballen.de"
	wa, err := NewWebAuthnForRequest(req, true, []string{"https://core.pfotenballen.de", "https://evil.example"})
	if err != nil {
		t.Fatalf("NewWebAuthnForRequest: %v", err)
	}
	if wa.Config.RPID != "core.pfotenballen.de" {
		t.Fatalf("RPID = %q", wa.Config.RPID)
	}
	if len(wa.Config.RPOrigins) != 1 || wa.Config.RPOrigins[0] != "https://core.pfotenballen.de" {
		t.Fatalf("unexpected origins: %v", wa.Config.RPOrigins)
	}
}
