package modules

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestServiceScopes(t *testing.T) {
	pub, priv := sdk.DeriveTokenKeyPair([]byte("test"))
	m := NewManager(nil, priv, "")
	for _, id := range []string{"core.finance", "core.accounting", "core.mail", "core.llm-sorter"} {
		m.cache[id] = &ModuleRecord{ID: id, Status: "active", ApprovedPermissions: sdk.Permissions{API: []string{"*", "finance:read_business_feed", "mail:read_body"}}}
	}
	for _, scopes := range [][]string{nil, {"*"}, {"finance:*"}, {"mail:read_body"}, {"finance:read_business_feed", "finance:write"}} {
		if _, err := m.ServiceToken("core.accounting", "core.finance", scopes...); err == nil {
			t.Errorf("accepted %q", scopes)
		}
	}
	for _, tc := range []struct {
		id, aud, scope string
		request        []string
	}{
		{"core.accounting", "core.finance", "finance:read_business_feed", []string{"finance:read_business_feed"}},
		{"core.llm-sorter", "core.mail", "mail:read_body", nil},
	} {
		token, err := m.ServiceToken(tc.id, tc.aud, tc.request...)
		if err != nil {
			t.Fatal(err)
		}
		c, err := sdk.VerifyModuleTokenEd25519(pub, token, tc.aud)
		if err != nil || len(c.API) != 1 || c.API[0] != tc.scope || c.ExpiresAt-c.IssuedAt != 600 {
			t.Fatal(c, err)
		}
	}
	u := &auth.User{ID: "alice", Role: "admin"}
	token, err := m.AssistantToolToken(u, "core.mail", "mail:send")
	if err != nil {
		t.Fatal(err)
	}
	c, err := sdk.VerifyModuleTokenEd25519(pub, token, "core.mail")
	if err != nil || c.Subject != u.ID || c.Role != u.Role || c.ModuleID != "core.assistant" || c.ExpiresAt-c.IssuedAt != 60 || len(c.API) != 1 || c.API[0] != "mail:send" {
		t.Fatal(c, err)
	}
	m.cache["core.mail"].Status = "disabled"
	if _, err = m.AssistantToolToken(u, "core.mail", "mail:send"); err == nil {
		t.Fatal("disabled target")
	}
	if _, err = m.ServiceToken("core.llm-sorter", "core.mail"); err == nil {
		t.Fatal("disabled target")
	}
}
func TestAccountingRetention(t *testing.T) {
	m := NewManager(nil, nil, "")
	if _, err := m.UninstallModule(t.Context(), "core.accounting", true); !errors.Is(err, ErrRetentionProtected) {
		t.Fatal(err)
	}
	for _, hash := range []string{strings.Repeat("x", 64), strings.Repeat("a", 63), strings.Repeat("a", 64)} {
		_, err := m.UninstallModuleWithConfirm(t.Context(), "core.accounting", true, hash)
		if errors.Is(err, ErrRetentionProtected) == (hash == strings.Repeat("a", 64)) {
			t.Fatal(hash, err)
		}
	}
}

func TestFinanceAndAccountingEnvironment(t *testing.T) {
	m := NewManager(nil, nil, "")
	m.SetRuntimeOptions(RuntimeOptions{MasterKeyHex: "master", InternalSecret: "internal"})
	for _, tc := range []struct {
		id, mount, forbidden string
		expected             []string
	}{
		{"core.finance", "/data/finance", "HOMECORE_INTERNAL_SECRET=", []string{"HOMECORE_MASTER_KEY=master", "FINANCE_DATA_DIR=/data/finance", "OLLAMA_URL=http://host.docker.internal:11434", "OLLAMA_MODEL=qwen3.5:4b"}},
		{"core.accounting", "/data/accounting-vault", "HOMECORE_MASTER_KEY=", []string{"HOMECORE_INTERNAL_SECRET=internal", "FINANCE_URL=http://finance:8085", "MAIL_URL=http://mail:8081", "ACCOUNTING_VAULT_DIR=/data/accounting-vault"}},
	} {
		rec := &ModuleRecord{ID: tc.id}
		env, _, err := m.buildModuleEnv(rec, nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range tc.expected {
			if !slices.Contains(env, item) {
				t.Error("missing", item)
			}
		}
		if strings.Contains(strings.Join(env, " "), tc.forbidden) {
			t.Fatal("unexpected credential")
		}
		if binds := m.buildModuleBinds(rec); len(binds) != 1 || !strings.HasSuffix(binds[0], ":"+tc.mount) {
			t.Fatal(binds)
		}
	}
	if checkUserEnvVar("core.accounting", "OLLAMA_URL", "x") == nil || checkUserEnvVar("test.module", "FINANCE_URL", "x") == nil {
		t.Fatal("reserved override")
	}
}
