package tsbridge

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

func call(b *Bridge, method, path, body string, admin bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	signRequest(r, admin)
	w := httptest.NewRecorder()
	b.Routes(sdk.NewStaticKeyProvider(testPub)).ServeHTTP(w, r)
	return w
}

func TestStandby(t *testing.T) {
	if _, err := New("file:///bad", ""); err == nil {
		t.Error("invalid core URL")
	}
	b, err := New("http://core:8080", "")
	if err != nil {
		t.Fatal(err)
	}
	if call(b, "GET", "/healthz", "", false).Code != 200 || !strings.Contains(call(b, "GET", "/status", "", false).Body.String(), "standby") {
		t.Error("standby unavailable")
	}
	if call(b, "POST", "/configure", "{}", true).Code != 400 || call(b, "POST", "/configure", "{}", false).Code != 403 || call(b, "POST", "/disconnect", "", false).Code != 403 {
		t.Error("invalid admin control")
	}
	b.Disconnect()
}

func TestProxyAndDisconnect(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RequestURI() != "/api/test?q=ok" || r.Header.Get("Authorization") != "Bearer abc" || r.Header.Get("X-Forwarded-For") == "fake" {
			t.Error("request forwarding")
		}
		w.Write([]byte("proxied"))
	}))
	defer upstream.Close()
	b, err := New(upstream.URL, "")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b.listen = func(ctx context.Context, key string) (net.Listener, string, io.Closer, error) {
		if key != "private" {
			t.Error("key missing")
		}
		return ln, "https://homecore.example", io.NopCloser(strings.NewReader("")), nil
	}
	defer b.Disconnect()
	w := call(b, "POST", "/configure", `{"auth_key":"private"}`, true)
	if w.Code != 200 || strings.Contains(w.Body.String(), "private") {
		t.Fatal(w.Body)
	}
	client := http.Client{Timeout: 3 * time.Second}
	req, _ := http.NewRequest("GET", "http://"+ln.Addr().String()+"/api/test?q=ok", nil)
	req.Header.Set("Authorization", "Bearer abc")
	req.Header.Set("X-Forwarded-For", "fake")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	if string(data) != "proxied" || b.Status().State != "connected" || b.Configure("again") == nil {
		t.Fatal(b.Status())
	}
	if call(b, "POST", "/disconnect", "", true).Code != 200 || b.Status().State != "standby" {
		t.Fatal(b.Status())
	}
}

func TestCancelStartup(t *testing.T) {
	b, _ := New("https://core", "")
	b.listen = func(ctx context.Context, key string) (net.Listener, string, io.Closer, error) {
		<-ctx.Done()
		return nil, "", nil, ctx.Err()
	}
	if err := b.Configure("test"); err != nil {
		t.Fatal(err)
	}
	b.Disconnect()
	if b.Status().State != "standby" {
		t.Fatal(b.Status())
	}
}

var testPub, testPriv = sdk.DeriveTokenKeyPair([]byte("test only"))

func signRequest(r *http.Request, admin bool) {
	role := "user"
	if admin {
		role = "admin"
	}
	token, err := sdk.IssueModuleTokenEd25519(testPriv, sdk.ModuleClaims{ModuleID: "core", Audience: "core.tailscale", Role: role})
	if err != nil {
		panic(err)
	}
	r.Header.Set(sdk.HeaderModuleToken, token)
	r.Header.Set(sdk.HeaderUserRole, "admin") // Spoofed headers must not elevate a user.
}
