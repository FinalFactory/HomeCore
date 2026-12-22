package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/bus"
	"github.com/homecore/homecore/core/internal/config"
	"github.com/homecore/homecore/core/internal/db"
	"github.com/homecore/homecore/core/internal/modules"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestOriginAndHeaders(t *testing.T) {
	h := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	r := httptest.NewRequest("GET", "https://home/", nil)
	r.Header.Set("Origin", "https://untrusted")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("reflected untrusted origin")
	}
	if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "frame-src 'self'") || !strings.Contains(policy, "frame-ancestors 'none'") || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal(w.Header())
	}
	for _, key := range []string{"X-Content-Type-Options", "Referrer-Policy", "X-Frame-Options", "Content-Security-Policy", "Strict-Transport-Security"} {
		if w.Header().Get(key) == "" {
			t.Errorf("missing %s", key)
		}
	}
	r = httptest.NewRequest("POST", "https://home/api/auth/login", strings.NewReader("invalid"))
	r.Header.Set("Origin", "https://untrusted")
	w = httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("cross-site login returned %d", w.Code)
	}
}

func TestProxyBoundary(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	master := make([]byte, 32)
	pub, priv := sdk.DeriveTokenKeyPair(master)
	m := modules.NewManager(pool, priv, "")
	s := New(config.Config{}, pool, nil, &bus.Bus{}, m)
	name := uuid.NewString()
	u, err := s.authSvc.CreateUser(ctx, name, name, "test-password", "member")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM users WHERE id=$1", u.ID)
	token, _, err := s.authSvc.Authenticate(ctx, name, "test-password", "test")
	if err != nil {
		t.Fatal(err)
	}
	id := "test." + name
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range []string{"Cookie", "Authorization", sdk.HeaderUserRole, "X-HomeCore-Fake"} {
			if r.Header.Get(key) != "" {
				t.Errorf("forwarded %s", key)
			}
		}
		if r.URL.RawQuery != "keep=yes" || r.URL.Path != "/resource" {
			t.Errorf("unexpected URL %s", r.URL)
		}
		claims, err := sdk.VerifyModuleTokenEd25519(pub, r.Header.Get(sdk.HeaderModuleToken), id)
		if err != nil || claims.Subject != u.ID || claims.Role != "member" || claims.ModuleID != "core" || !claims.HasAPI("test:read") {
			t.Errorf("invalid proxy claims %v %v", claims, err)
		}
		w.Header().Set("Set-Cookie", "malicious=1")
		w.Header().Set("Content-Type", "text/html")
	}))
	defer upstream.Close()
	raw := "id: " + id + "\nname: Test\nversion: 1.0.0\nruntime: {type: external, port: 8080, endpoint: " + upstream.URL + "}\npermissions: {api: [test:read]}"
	if _, err = m.RegisterManifest(ctx, []byte(raw), "", false); err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM modules WHERE id=$1", id)
	if _, err = m.ApproveModule(ctx, id, nil); err != nil {
		t.Fatal(err)
	}
	h := s.Routes()
	r := httptest.NewRequest("GET", "/m/"+id+"/resource?token=leak&keep=yes&%74oken=more", nil)
	r.Header.Set("Cookie", "homecore_session="+token)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set(sdk.HeaderUserRole, "admin")
	r.Header.Set("X-HomeCore-Fake", "forgery")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Set-Cookie") != "" || !strings.Contains(strings.Join(w.Header().Values("Content-Security-Policy"), ","), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("unsafe response %d %v", w.Code, w.Header())
	}
	for _, path := range []string{"/api/modules/register", "/api/modules/" + id + "/approve", "/api/approvals/example/resolve"} {
		r := httptest.NewRequest("POST", path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("member POST %s: %d", path, w.Code)
		}
	}
	for _, test := range []struct{ method, path string }{
		{"PUT", "/api/assistant/settings"},
		{"POST", "/m/" + id + "/assistant/execute/raw"},
	} {
		r := httptest.NewRequest(test.method, test.path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("member %s %s: %d", test.method, test.path, w.Code)
		}
	}
	old := m.Get(id)
	rec, err := m.RegisterManifest(ctx, []byte(raw), "http://different", false)
	if err != nil || rec.Status != "pending_approval" {
		t.Fatalf("changed endpoint: %v %v", rec, err)
	}
	if _, err = m.ApproveModule(ctx, id, &old.ManifestSHA256); !errors.Is(err, modules.ErrChanged) {
		t.Fatalf("stale approval accepted: %v", err)
	}
	if _, err = m.ApproveModule(ctx, id, &rec.ManifestSHA256); err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(raw, "port: 8080", "port: 8081", 1)
	rec, err = m.RegisterManifest(ctx, []byte(updated), "http://different", false)
	if err != nil || rec.Status != "pending_approval" {
		t.Fatalf("runtime change: %v %v", rec, err)
	}
	data, _ := json.Marshal(rec)
	if !strings.Contains(string(data), "manifest_sha256") {
		t.Error("missing manifest digest")
	}
}

func TestSetupRace(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	s := New(config.Config{}, pool, nil, &bus.Bus{}, modules.NewManager(pool, nil, ""))
	if empty, err := s.authSvc.NeedsSetup(ctx); err != nil {
		t.Fatal(err)
	} else if !empty {
		t.Skip("requires empty users table")
	}
	h := s.Routes()
	codes := make(chan int, 4)
	for range cap(codes) {
		name := uuid.NewString()
		defer pool.Exec(ctx, "DELETE FROM users WHERE username=$1", name)
		go func() {
			r := httptest.NewRequest("POST", "/api/auth/setup", strings.NewReader(`{"username":"`+name+`","password":"testing123"}`))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			codes <- w.Code
		}()
	}
	counts := map[int]int{}
	for range cap(codes) {
		counts[<-codes]++
	}
	if counts[201] != 1 || counts[409] != 3 {
		t.Errorf("setup race: %v", counts)
	}
}

func testPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv("HOMECORE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires HOMECORE_TEST_DATABASE_URL")
	}
	ctx := t.Context()
	pool, err := db.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func TestServiceTokenExchange(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	t.Setenv("HOMECORE_MASTER_KEY", strings.Repeat("ab", 32))
	t.Setenv("HOMECORE_INTERNAL_SECRET", "test-secret")
	cfg := config.Load()
	m := modules.NewManager(pool, cfg.TokenPrivateKey, "")
	var existing bool
	if err := pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM modules WHERE id LIKE 'core.%')").Scan(&existing); err != nil {
		t.Fatal(err)
	}
	if existing {
		t.Skip("requires disposable DB with no core modules")
	}
	for _, name := range []string{"mail", "llm-sorter"} {
		raw, err := os.ReadFile("../../../modules/" + name + "/module.yaml")
		if err != nil {
			t.Fatal(err)
		}
		rec, err := m.RegisterManifest(ctx, raw, "", true)
		if err != nil {
			t.Fatal(err)
		}
		defer pool.Exec(ctx, "DELETE FROM modules WHERE id=$1", rec.ID)
	}
	h := New(cfg, pool, nil, &bus.Bus{}, m).Routes()
	srv := httptest.NewServer(h)
	defer srv.Close()
	pub, err := sdk.NewCoreKeyProvider(srv.URL, nil).Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(key, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/internal/service-token", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+key)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("exchange status %d, want %d", w.Code, status)
		}
		var result struct{ Token string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Token
	}
	body := `{"module_id":"core.llm-sorter","audience":"core.mail"}`
	exchange("wrong", body, 401)
	exchange(cfg.InternalSecret, strings.Replace(body, "core.mail", "core.calendar", 1), 403)
	exchange(cfg.InternalSecret, body+strings.Repeat(" ", apiLimit), 400)
	exchange(cfg.InternalSecret, `{"module_id":"core.llm-sorter","audience":"core.mail","scopes":["mail:read_body"]}`, 200)
	exchange(cfg.InternalSecret, `{"module_id":"core.llm-sorter","audience":"core.mail","scopes":["*"]}`, 403)
	tok := exchange(cfg.InternalSecret, body, 200)
	claims, err := sdk.VerifyModuleTokenEd25519(pub, tok, "core.mail")
	if err != nil || claims.ModuleID != "core.llm-sorter" || len(claims.API) != 1 || claims.API[0] != "mail:read_body" || claims.ExpiresAt-claims.IssuedAt != 600 || claims.Subject != "" || claims.Role != "" {
		t.Fatalf("service claims %v %v", claims, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE modules SET approved_permissions='{}' WHERE id='core.llm-sorter'"); err != nil {
		t.Fatal(err)
	}
	if err = m.ReloadCache(ctx); err != nil {
		t.Fatal(err)
	}
	exchange(cfg.InternalSecret, body, 403)
}

func TestLoginLimits(t *testing.T) {
	var l loginLimiter
	for i := range 5 {
		if !l.allow(fmt.Sprintf("192.0.2.%d:80", i), " Alice ") {
			t.Fatal("early limit")
		}
	}
	if l.allow("192.0.2.7:80", "alice") {
		t.Error("name limit bypassed")
	}
	for i := range 30 {
		if !l.allow(fmt.Sprintf("192.0.2.8:%d", i), fmt.Sprint(i)) {
			t.Fatal("early IP limit")
		}
	}
	if l.allow("192.0.2.8:8000", "other") {
		t.Error("IP limit bypassed")
	}
	h := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	for _, path := range []string{"/api/auth/login", "/api/auth/setup"} {
		for _, body := range []string{`{"username":"` + strings.Repeat("x", authLimit) + `"}`, `{"extra":true}`, `{}{}`} {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest("POST", path, strings.NewReader(body)))
			if w.Code != 400 {
				t.Errorf("%s returned %d", path, w.Code)
			}
		}
	}
}

func TestTrustedOrigins(t *testing.T) {
	t.Setenv("HOMECORE_MASTER_KEY", strings.Repeat("ab", 32))
	t.Setenv("HOMECORE_TRUSTED_PROXIES", "192.0.2.0/24")
	t.Setenv("HOMECORE_ALLOWED_ORIGINS", "https://app, https://second")
	cfg := config.Load()
	h := New(cfg, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	for _, tc := range []struct {
		origin, remote string
		code           int
		secure, cors   bool
	}{
		{"", "192.0.2.1:123", 200, true, false},
		{"https://home", "192.0.2.1:123", 200, true, false},
		{"https://home", "203.0.113.1:123", 403, false, false},
		{"https://second", "203.0.113.1:123", 200, false, true},
		{"https://app.invalid", "192.0.2.1:123", 403, true, false},
	} {
		r := httptest.NewRequest("GET", "http://home/api/healthz", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("Origin", tc.origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || (w.Header().Get("Strict-Transport-Security") != "") != tc.secure || (w.Header().Get("Access-Control-Allow-Origin") != "") != tc.cors || strings.Contains(w.Body.String(), "nats_url") {
			t.Errorf("origin %#v: %d %v", tc, w.Code, w.Header())
		}
	}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Error("missing CSRF check")
	}
}

func TestSPA(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("index"), 0600); err != nil {
		t.Fatal(err)
	}
	h := (&Server{cfg: config.Config{WebDir: dir}}).spaHandler()
	for path, code := range map[string]int{"/": 200, "/inbox": 200, "/..%5Coutside": 404} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != code || code == 200 && w.Body.String() != "index" {
			t.Errorf("%s returned %d %s", path, w.Code, w.Body.String())
		}
	}
}

func TestDashboardModules(t *testing.T) {
	ctx := t.Context()
	pool := testPool(t)
	master := make([]byte, 32)
	pub, priv := sdk.DeriveTokenKeyPair(master)
	docker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			fmt.Fprint(w, "OK")
			return
		}
		fmt.Fprint(w, "[]")
	}))
	defer docker.Close()
	m := modules.NewManager(pool, priv, docker.URL)
	s := New(config.Config{}, pool, nil, &bus.Bus{}, m)
	name := uuid.NewString()
	u, err := s.authSvc.CreateUser(ctx, name, name, "test-password", "member")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Exec(ctx, "DELETE FROM users WHERE id=$1", u.ID)
	token, _, err := s.authSvc.Authenticate(ctx, name, "test-password", "test")
	if err != nil {
		t.Fatal(err)
	}
	id := "core." + name
	if err := s.skinMgr.Load(ctx, "../../../skins"); err != nil {
		t.Fatal(err)
	}
	h := s.Routes()
	get := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Errorf("%s: %d %s", path, w.Code, w.Body)
		}
		return w
	}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" {
			return
		}
		claims, err := sdk.VerifyModuleTokenEd25519(pub, r.Header.Get(sdk.HeaderModuleToken), id)
		if err != nil || claims.Subject != u.ID {
			t.Error("wrong module token")
		}
		if r.URL.Path == "/widget" {
			fmt.Fprint(w, `{"module_id":"spoof","title":"Test","status":"ok","updated_at":"2026-01-01T12:00:00Z"}`)
			return
		}
		w.Header().Set("Content-Type", "text/html")
	}))
	defer upstream.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer down.Close()
	register := func(mid, endpoint, kind string) *modules.ModuleRecord {
		raw := fmt.Sprintf("id: %s\nname: Test\nversion: 1.0.0\nruntime: {type: %s, image: demo, port: 8080, endpoint: %s}\npermissions: {api: [demo]}\nui: {nav_items: [{label: Test, path: /m/%s/ui/}], settings_path: '/ui/?view=settings', widget: {enabled: true}}", mid, kind, endpoint, mid)
		rec, err := m.RegisterManifest(ctx, []byte(raw), "", true)
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}
	defer pool.Exec(ctx, "DELETE FROM modules WHERE id=ANY($1)", []string{id, id + "x", id + "z"})
	catalog := id + "x"
	var manifest struct {
		Nav []struct {
			ModuleID string `json:"module_id"`
		}
		Sections []struct{ Path string } `json:"settings_sections"`
	}
	for range 2 {
		if rec := register(catalog, down.URL, "container"); rec.Status != "available" {
			t.Errorf("catalog status %s", rec.Status)
		}
	}
	if err := json.Unmarshal(get("/api/ui/manifest").Body.Bytes(), &manifest); err != nil || len(manifest.Nav) != 0 || manifest.Sections == nil || len(manifest.Sections) != 0 {
		t.Errorf("fresh UI %+v %v", manifest, err)
	}
	if _, err := m.ApproveModule(ctx, catalog, nil); err != nil {
		t.Fatal(err)
	} // legacy active row
	if rec := register(id, upstream.URL, "container"); rec.Status != "active" {
		t.Error("healthy Compose module hidden")
	}
	register(id+"z", down.URL, "external")
	if _, err := m.ApproveModule(ctx, id+"z", nil); err != nil {
		t.Fatal(err)
	}
	go m.PollHealth(ctx)
	for deadline := time.Now().Add(time.Second); !m.Get(id).Healthy; {
		if time.Now().After(deadline) {
			t.Fatal("health poll failed")
		}
		time.Sleep(time.Millisecond)
	}
	if err := json.Unmarshal(get("/api/ui/manifest").Body.Bytes(), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Nav) != 2 || len(manifest.Sections) != 2 || manifest.Sections[0].Path != "/m/"+id+"/ui/?view=settings" {
		t.Errorf("unexpected UI %+v", manifest)
	}
	for _, path := range []string{"ui", "ui/", "ui/assets.js", "uifile", "attachment"} {
		w := get("/m/" + id + "/" + path)
		csp := strings.Join(w.Header().Values("Content-Security-Policy"), ",")
		if path == "ui" || strings.HasPrefix(path, "ui/") {
			if strings.Contains(csp, "sandbox") || !strings.Contains(csp, "frame-ancestors 'self'") || w.Header().Get("X-Frame-Options") != "SAMEORIGIN" {
				t.Errorf("%s: %v", path, w.Header())
			}
		} else if !strings.Contains(csp, "sandbox") {
			t.Error("unsafe attachment")
		}
	}
	var result struct{ Widgets []sdk.ModuleWidget }
	if err := json.Unmarshal(get("/api/dashboard/widgets").Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	ws := result.Widgets
	if len(ws) != 2 || ws[0].ModuleID != id || ws[0].Status != "ok" || ws[1].ModuleID != id+"z" || ws[1].Status != "error" || len(ws[1].Alerts) != 1 || ws[1].Alerts[0].Level != "error" || ws[1].StatusText != "Unreachable" {
		t.Errorf("unexpected widgets %+v", ws)
	}
}
