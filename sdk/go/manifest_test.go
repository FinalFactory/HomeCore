package sdk

import (
	"testing"
	"time"
)

func TestParseManifestAndDiffPermissions(t *testing.T) {
	v1 := []byte(`
id: core.mail
name: Mail Module
version: 0.1.0
runtime:
  type: container
  image: ghcr.io/homecore/mod-mail:0.1.0
  port: 8081
  health_path: /healthz
permissions:
  api:
    - notifications:send
  events:
    publish:
      - mail.received
  network:
    egress:
      - description: Upstream IMAP/SMTP servers
        ports: [993, 465, 587]
        configurable_host: true
  secrets:
    - mail_account_credentials
ui:
  nav_items:
    - label: Mail
      icon: mail
      path: /mail
      mobile_mode: native
`)
	m1, err := ParseManifest(v1)
	if err != nil {
		t.Fatalf("unexpected error parsing v1 manifest: %v", err)
	}
	if m1.ID != "core.mail" {
		t.Fatalf("expected id core.mail, got %s", m1.ID)
	}

	nextPerms := m1.Permissions
	nextPerms.API = append(append([]string{}, m1.Permissions.API...), "calendar:create")
	diff := DiffPermissions(m1.Permissions, nextPerms)
	if !diff.RequiresApproval() {
		t.Fatal("expected diff to require approval when new API permission is added")
	}
	if len(diff.AddedAPI) != 1 || diff.AddedAPI[0] != "calendar:create" {
		t.Fatalf("unexpected added API permissions: %+v", diff.AddedAPI)
	}
}

func TestModuleTokenRoundTrip(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	tok, err := IssueModuleToken(secret, ModuleClaims{
		ModuleID:  "core.mail",
		API:       []string{"notifications:send"},
		Publish:   []string{"mail.*"},
		ExpiresAt: time.Now().Add(time.Hour).Unix(),
	})
	if err != nil {
		t.Fatalf("issue token: %v", err)
	}
	claims, err := VerifyModuleToken(secret, tok)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if !claims.HasAPI("notifications:send") || claims.HasAPI("calendar:delete") {
		t.Fatalf("unexpected API claims: %+v", claims.API)
	}
	if !claims.CanPublish("mail.received") || claims.CanPublish("cloud.deleted") {
		t.Fatalf("unexpected publish check")
	}
}
