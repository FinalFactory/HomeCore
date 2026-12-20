package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/bus"
	"github.com/homecore/homecore/core/internal/config"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/version"
	"github.com/jackc/pgx/v5/pgxpool"
)

var pairingCodePattern = regexp.MustCompile(`^[A-HJ-NP-Z2-9]{4}-[A-HJ-NP-Z2-9]{4}$`)

// deviceTestServer returns a Core backed by the test database.
func deviceTestServer(t *testing.T) (*Server, http.Handler, *pgxpool.Pool) {
	t.Helper()
	pool := testPool(t)
	s := New(config.Config{}, pool, nil, &bus.Bus{}, modules.NewManager(pool, nil, ""))
	return s, s.Routes(), pool
}

// testUser creates a throwaway account and signs it in once.
func testUser(t *testing.T, s *Server, pool *pgxpool.Pool, role, device string) (*auth.User, string) {
	t.Helper()
	name := uuid.NewString()
	u, err := s.authSvc.CreateUser(t.Context(), name, name, "test-password", role)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=$1", u.ID) })
	token, _, err := s.authSvc.Authenticate(t.Context(), name, "test-password", device)
	if err != nil {
		t.Fatal(err)
	}
	return u, token
}

// apiCall performs one request and decodes a JSON answer into out when given.
func apiCall(t *testing.T, h http.Handler, method, path, token, body string, want int, out any) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "http://home.example:8080"+path, strings.NewReader(body))
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s returned %d, want %d: %s", method, path, w.Code, want, w.Body.String())
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s: %v in %s", method, path, err, w.Body.String())
		}
	}
	return w
}

type pairCreated struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
	PairURI   string    `json:"pair_uri"`
}

type pairSession struct {
	User  auth.User `json:"user"`
	Token string    `json:"token"`
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestPairingCreateAndExchange(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	ctx := t.Context()
	u, token := testUser(t, s, pool, "member", "browser")

	// Only a signed-in user can mint a code.
	apiCall(t, h, "POST", "/api/auth/pair/create", "", "", 401, nil)

	var created pairCreated
	w := apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	if !pairingCodePattern.MatchString(created.Code) {
		t.Fatalf("code %q is not XXXX-XXXX from the unambiguous alphabet", created.Code)
	}
	if want := "homecore-pair://home.example:8080?code=" + created.Code; created.PairURI != want {
		t.Errorf("pair_uri = %q, want %q", created.PairURI, want)
	}
	if ttl := time.Until(created.ExpiresAt); ttl < 4*time.Minute || ttl > 5*time.Minute+10*time.Second {
		t.Errorf("code expires in %s, want about 5 minutes", ttl)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("pairing code response may be cached")
	}

	// The database holds the hash of the bare code and never the code itself.
	bare := strings.ReplaceAll(created.Code, "-", "")
	var stored, owner string
	if err := pool.QueryRow(ctx, "SELECT code_hash, user_id FROM pairing_codes WHERE user_id=$1", u.ID).Scan(&stored, &owner); err != nil {
		t.Fatal(err)
	}
	if stored != sha256Hex(bare) || stored == bare || stored == created.Code || owner != u.ID {
		t.Fatalf("stored %q for code %q", stored, created.Code)
	}

	// Malformed and unknown codes are refused, and do not consume the real one.
	// (The limiter allows five exchange attempts a minute, so this test makes five.)
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"ZZZZ-ZZZZ"}`, 401, nil)
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `not json`, 400, nil)

	// The device types the code its own way: lower case, a space instead of the dash.
	typed := strings.ToLower(bare[:4]) + " " + strings.ToLower(bare[4:])
	var paired pairSession
	w = apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+typed+`","device_name":"  Pixel\t9  "}`, 200, &paired)
	if paired.User.ID != u.ID || paired.User.Username != u.Username || paired.User.Role != "member" || paired.Token == "" || paired.Token == token {
		t.Fatalf("exchange answered %+v", paired)
	}
	// Same shape as a password login: exactly "user" and "token".
	var shape map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &shape); err != nil || len(shape) != 2 || shape["user"] == nil || shape["token"] == nil {
		t.Errorf("exchange response shape %s", w.Body.String())
	}
	if cookie := w.Header().Get("Set-Cookie"); !strings.Contains(cookie, paired.Token) || !strings.Contains(cookie, "HttpOnly") {
		t.Errorf("exchange did not set the session cookie: %q", cookie)
	}

	// The new token is a real session of the same user, named after the device.
	var me struct {
		User auth.User `json:"user"`
	}
	apiCall(t, h, "GET", "/api/auth/me", paired.Token, "", 200, &me)
	if me.User.ID != u.ID {
		t.Fatalf("paired session belongs to %s", me.User.ID)
	}
	var device string
	if err := pool.QueryRow(ctx, "SELECT device_name FROM sessions WHERE token_hash=$1", sha256Hex(paired.Token)).Scan(&device); err != nil || device != "Pixel 9" {
		t.Errorf("paired session device %q %v", device, err)
	}

	// Single use: the same code never works twice, in any spelling.
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+created.Code+`"}`, 401, nil)
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+typed+`"}`, 401, nil)
	var left int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM pairing_codes WHERE user_id=$1", u.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d pairing codes left after exchange (%v)", left, err)
	}
}

func TestPairingCodeExpires(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	ctx := t.Context()
	u, token := testUser(t, s, pool, "member", "browser")

	var created pairCreated
	apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	if _, err := pool.Exec(ctx, "UPDATE pairing_codes SET expires_at = NOW() - INTERVAL '1 second' WHERE user_id=$1", u.ID); err != nil {
		t.Fatal(err)
	}
	before := sessionCount(t, pool, u.ID)
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+created.Code+`"}`, 401, nil)
	if after := sessionCount(t, pool, u.ID); after != before {
		t.Fatalf("an expired code opened a session (%d -> %d)", before, after)
	}

	// Issuing the next code sweeps expired ones out.
	apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	var total, expired int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*), COUNT(*) FILTER (WHERE expires_at <= NOW()) FROM pairing_codes WHERE user_id=$1", u.ID).Scan(&total, &expired); err != nil {
		t.Fatal(err)
	}
	if total != 1 || expired != 0 {
		t.Errorf("after reissue: %d codes, %d expired", total, expired)
	}

	// A user cannot stockpile live codes; the oldest are dropped.
	first := created.Code
	for range 7 {
		apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	}
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM pairing_codes WHERE user_id=$1", u.ID).Scan(&total); err != nil || total != 5 {
		t.Errorf("%d live codes for one user (%v), want 5", total, err)
	}
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+first+`"}`, 401, nil)
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+created.Code+`"}`, 200, nil)

	// Removing the account removes its codes.
	apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	if _, err := pool.Exec(ctx, "DELETE FROM users WHERE id=$1", u.ID); err != nil {
		t.Fatal(err)
	}
	apiCall(t, h, "POST", "/api/auth/pair/exchange", "", `{"code":"`+created.Code+`"}`, 401, nil)
}

// Two devices racing for one code: exactly one of them gets a session.
func TestPairingExchangeRace(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	u, token := testUser(t, s, pool, "member", "browser")
	var created pairCreated
	apiCall(t, h, "POST", "/api/auth/pair/create", token, "", 201, &created)
	before := sessionCount(t, pool, u.ID)

	const racers = 4 // stays under the limiter's five attempts per minute
	codes := make([]int, racers)
	var wg sync.WaitGroup
	for i := range racers {
		wg.Go(func() {
			r := httptest.NewRequest("POST", "/api/auth/pair/exchange", strings.NewReader(`{"code":"`+created.Code+`"}`))
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			codes[i] = w.Code
		})
	}
	wg.Wait()
	counts := map[int]int{}
	for _, code := range codes {
		counts[code]++
	}
	if counts[200] != 1 || counts[401] != racers-1 {
		t.Fatalf("exchange race: %v", counts)
	}
	if after := sessionCount(t, pool, u.ID); after != before+1 {
		t.Fatalf("sessions %d -> %d, want exactly one more", before, after)
	}
}

func sessionCount(t *testing.T, pool *pgxpool.Pool, userID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), "SELECT COUNT(*) FROM sessions WHERE user_id=$1", userID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The exchange endpoint is public, so guessing must be throttled before the
// code is even looked at. Malformed codes never reach the database, which
// lets this run without one.
func TestPairingExchangeRateLimit(t *testing.T) {
	h := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	post := func(remote, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/api/auth/pair/exchange", strings.NewReader(body))
		r.RemoteAddr = remote
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for i := range 5 {
		if w := post("192.0.2.1:1000", `{"code":"0000-0000"}`); w.Code != 401 {
			t.Fatalf("attempt %d returned %d: %s", i+1, w.Code, w.Body.String())
		}
	}
	for _, remote := range []string{"192.0.2.1:1000", "192.0.2.1:2000"} {
		w := post(remote, `{"code":"0000-0000"}`)
		if w.Code != 429 || w.Header().Get("Retry-After") != "60" {
			t.Errorf("attempt from %s after the limit returned %d (Retry-After %q)", remote, w.Code, w.Header().Get("Retry-After"))
		}
	}
	// A different client IP is not locked out by one IP's failed attempts.
	if w := post("198.51.100.7:1000", `{"code":"0000-0000"}`); w.Code != 401 {
		t.Errorf("separate IP should not be locked out by another IP, got %d", w.Code)
	}
	// Throttled requests are refused before their body is read.
	if w := post("192.0.2.1:1000", `not json`); w.Code != 429 {
		t.Errorf("malformed body after the limit returned %d", w.Code)
	}
	// Password logins keep their own budget.
	r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"extra":true}`))
	r.RemoteAddr = "203.0.113.9:1000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Errorf("login after pairing limit returned %d", w.Code)
	}
}

func TestPairingExchangeRejectsBadBodies(t *testing.T) {
	h := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	for _, body := range []string{
		`{"code":"` + strings.Repeat("A", authLimit) + `"}`,
		`{"code":"ABCD-EFGH","user_id":"someone"}`,
		`{"code":"ABCD-EFGH"}{}`,
		``,
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/auth/pair/exchange", strings.NewReader(body)))
		if w.Code != 400 {
			t.Errorf("body %.40q returned %d", body, w.Code)
		}
	}
	// A browser on another site cannot drive the exchange.
	r := httptest.NewRequest("POST", "https://home/api/auth/pair/exchange", strings.NewReader(`{"code":"ABCD-EFGH"}`))
	r.Header.Set("Origin", "https://untrusted")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Errorf("cross-site exchange returned %d", w.Code)
	}
}

type sessionList struct {
	Sessions []auth.SessionInfo `json:"sessions"`
}

func TestSessionsListAndRevoke(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	ctx := t.Context()
	alice, browser := testUser(t, s, pool, "member", "Firefox on desktop")
	phone, _, err := s.authSvc.Authenticate(ctx, alice.Username, "test-password", "Pixel 9")
	if err != nil {
		t.Fatal(err)
	}
	bob, bobToken := testUser(t, s, pool, "admin", "Bob's laptop")
	if _, err := pool.Exec(ctx, "INSERT INTO sessions (id, token_hash, user_id, device_name, expires_at) VALUES ($1, $2, $3, 'expired device', NOW() - INTERVAL '1 hour')",
		uuid.NewString(), sha256Hex(uuid.NewString()), alice.ID); err != nil {
		t.Fatal(err)
	}

	apiCall(t, h, "GET", "/api/auth/sessions", "", "", 401, nil)

	var list sessionList
	w := apiCall(t, h, "GET", "/api/auth/sessions", browser, "", 200, &list)
	if len(list.Sessions) != 2 {
		t.Fatalf("listed %d sessions, want Alice's two live ones: %+v", len(list.Sessions), list.Sessions)
	}
	current, other := list.Sessions[0], list.Sessions[1]
	if !current.Current || current.DeviceName != "Firefox on desktop" || other.Current || other.DeviceName != "Pixel 9" {
		t.Fatalf("sessions = %+v", list.Sessions)
	}
	for _, sess := range list.Sessions {
		if sess.ID == "" || sess.CreatedAt.IsZero() || !sess.ExpiresAt.After(time.Now()) {
			t.Errorf("incomplete session %+v", sess)
		}
	}
	// Neither a token nor its hash may appear, and ids must not be derived from them.
	body := w.Body.String()
	for _, secret := range []string{browser, phone, sha256Hex(browser), sha256Hex(phone), "token"} {
		if strings.Contains(body, secret) {
			t.Errorf("session list leaks %q: %s", secret, body)
		}
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("session list may be cached")
	}

	// From the phone, the phone is the current session.
	apiCall(t, h, "GET", "/api/auth/sessions", phone, "", 200, &list)
	if len(list.Sessions) != 2 || !list.Sessions[0].Current || list.Sessions[0].ID != other.ID || list.Sessions[1].Current {
		t.Fatalf("sessions seen from the phone = %+v", list.Sessions)
	}

	// Bob, even as an admin, can neither see nor revoke Alice's sessions.
	var bobs sessionList
	apiCall(t, h, "GET", "/api/auth/sessions", bobToken, "", 200, &bobs)
	if len(bobs.Sessions) != 1 || !bobs.Sessions[0].Current || bobs.Sessions[0].DeviceName != "Bob's laptop" {
		t.Fatalf("Bob sees %+v", bobs.Sessions)
	}
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+other.ID, bobToken, "", 404, nil)
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+current.ID, bobToken, "", 404, nil)
	apiCall(t, h, "GET", "/api/auth/me", phone, "", 200, nil)
	apiCall(t, h, "GET", "/api/auth/me", browser, "", 200, nil)

	// Unknown ids, and a token hash used as an id, are not found.
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+uuid.NewString(), browser, "", 404, nil)
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+sha256Hex(phone), browser, "", 404, nil)
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+other.ID, "", "", 401, nil)

	// Alice signs the phone out from the browser; the phone's token dies at once.
	var revoked struct {
		OK      bool `json:"ok"`
		Current bool `json:"current"`
	}
	w = apiCall(t, h, "DELETE", "/api/auth/sessions/"+other.ID, browser, "", 200, &revoked)
	if !revoked.OK || revoked.Current || w.Header().Get("Set-Cookie") != "" {
		t.Fatalf("revoking another device: %+v cookie %q", revoked, w.Header().Get("Set-Cookie"))
	}
	apiCall(t, h, "GET", "/api/auth/me", phone, "", 401, nil)
	apiCall(t, h, "GET", "/api/auth/me", browser, "", 200, nil)
	apiCall(t, h, "DELETE", "/api/auth/sessions/"+other.ID, browser, "", 404, nil)
	apiCall(t, h, "GET", "/api/auth/sessions", browser, "", 200, &list)
	if len(list.Sessions) != 1 || list.Sessions[0].ID != current.ID {
		t.Fatalf("after revoke: %+v", list.Sessions)
	}

	// Revoking the session in use is a sign-out: the cookie goes too.
	w = apiCall(t, h, "DELETE", "/api/auth/sessions/"+current.ID, browser, "", 200, &revoked)
	if !revoked.Current || !strings.Contains(w.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("revoking the current device: %+v cookie %q", revoked, w.Header().Get("Set-Cookie"))
	}
	apiCall(t, h, "GET", "/api/auth/me", browser, "", 401, nil)

	// Bob was never affected.
	apiCall(t, h, "GET", "/api/auth/me", bobToken, "", 200, nil)
	if n := sessionCount(t, pool, bob.ID); n != 1 {
		t.Errorf("Bob has %d sessions", n)
	}
}

func TestHealthReportsBuild(t *testing.T) {
	h := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, "")).Routes()
	var health struct {
		Status  string `json:"status"`
		Version string `json:"version"`
		Uptime  *int64 `json:"uptime_seconds"`
		Go      string `json:"go_version"`
		Docker  *bool  `json:"docker_available"`
	}
	apiCall(t, h, "GET", "/api/healthz", "", "", 200, &health)
	if health.Status != "ok" || health.Version != version.AppVersion || health.Go != runtime.Version() {
		t.Errorf("health = %+v", health)
	}
	if health.Uptime == nil || *health.Uptime < 0 || *health.Uptime > 60 || health.Docker == nil {
		t.Errorf("uptime %v docker %v", health.Uptime, health.Docker)
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+`).MatchString(version.AppVersion) {
		t.Errorf("version %q is not semantic", version.AppVersion)
	}
}

func TestUptimeCounts(t *testing.T) {
	s := New(config.Config{}, nil, nil, &bus.Bus{}, modules.NewManager(nil, nil, ""))
	s.started = time.Now().Add(-90 * time.Second)
	if got := s.buildInfo(map[string]any{})["uptime_seconds"].(int64); got < 90 || got > 95 {
		t.Errorf("uptime_seconds = %d", got)
	}
}

func TestManifestAndSkinsAreNotCached(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	if err := s.skinMgr.Load(t.Context(), "../../../skins"); err != nil {
		t.Fatal(err)
	}
	_, token := testUser(t, s, pool, "member", "browser")
	for _, path := range []string{"/api/skins", "/api/ui/manifest"} {
		var body map[string]json.RawMessage
		w := apiCall(t, h, "GET", path, token, "", 200, &body)
		if got := w.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s Cache-Control = %q", path, got)
		}
		if path == "/api/ui/manifest" {
			for _, key := range []string{"version", "uptime_seconds", "go_version", "docker_available"} {
				if body[key] == nil {
					t.Errorf("manifest lacks %s", key)
				}
			}
			if string(body["version"]) != `"`+version.AppVersion+`"` {
				t.Errorf("manifest version = %s", body["version"])
			}
		}
	}
}

func TestModuleConfigAndLogsNeedAdmin(t *testing.T) {
	s, h, pool := deviceTestServer(t)
	_, member := testUser(t, s, pool, "member", "browser")
	_, admin := testUser(t, s, pool, "admin", "browser")
	routes := []struct{ method, path, body string }{
		{"GET", "/api/modules/core.mail/config", ""},
		{"PUT", "/api/modules/core.mail/config", `{"env":{"MAIL_INITIAL_SYNC_DAYS":"7"}}`},
		{"GET", "/api/modules/core.mail/logs?tail=20", ""},
	}
	for _, route := range routes {
		apiCall(t, h, route.method, route.path, "", route.body, 401, nil)
		apiCall(t, h, route.method, route.path, member, route.body, 403, nil)
		// This Core has no Docker engine; an admin gets that far and no further.
		apiCall(t, h, route.method, route.path, admin, route.body, 503, nil)
	}
	apiCall(t, h, "PUT", "/api/modules/core.mail/config", admin, `{"env":{"A":1}}`, 400, nil)
	apiCall(t, h, "PUT", "/api/modules/core.mail/config", admin, `{"image":"evil:latest"}`, 400, nil)
}
