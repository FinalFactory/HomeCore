package api

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/blob"
)

func TestSSRFBlocksNonPublicAddresses(t *testing.T) {
	for _, ipStr := range []string{
		"127.0.0.1",
		"10.0.0.1",
		"172.16.0.5",
		"192.168.1.1",
		"169.254.169.254",
		"100.64.0.1",
		"0.0.0.0",
		"::1",
		"fc00::1",
		"fe80::1",
		"::ffff:127.0.0.1",
		"::ffff:10.0.0.2",
	} {
		if isPublicIP(net.ParseIP(ipStr)) {
			t.Fatalf("expected %s to be blocked as non-public", ipStr)
		}
	}
	for _, ipStr := range []string{"1.1.1.1", "8.8.8.8", "93.184.216.34", "2606:4700:4700::1111"} {
		if !isPublicIP(net.ParseIP(ipStr)) {
			t.Fatalf("expected %s to be allowed as public", ipStr)
		}
	}
	for _, badURL := range []string{
		"http://127.0.0.1/a.png",
		"http://localhost/a.png",
		"http://169.254.169.254/latest/meta-data",
		"http://core.internal/a.png",
		"file:///etc/passwd",
		"javascript:alert(1)",
	} {
		if _, err := validateRemoteImageURL(badURL); err == nil {
			t.Fatalf("expected %q to be rejected", badURL)
		}
	}
}

func TestHandleRemoteImagesProxyAndRawBlobRender(t *testing.T) {
	s, request := testServer(t)
	s.blobDir = t.TempDir()

	// Real 1x1 PNG bytes.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}

	imgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok.png":
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes)
		case "/not-image":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte("<html><script>alert(1)</script></html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer imgSrv.Close()

	// Default client blocks loopback httptest server.
	wBlocked := request(http.MethodPost, "/remote-images", map[string]any{
		"urls": []string{imgSrv.URL + "/ok.png"},
	}, http.StatusOK)
	var blockedResp struct {
		Images map[string]string `json:"images"`
		Failed int               `json:"failed"`
	}
	if err := json.Unmarshal(wBlocked.Body.Bytes(), &blockedResp); err != nil {
		t.Fatal(err)
	}
	if len(blockedResp.Images) != 0 || blockedResp.Failed != 1 {
		t.Fatalf("expected SSRF block on loopback, got %+v", blockedResp)
	}

	// With test client override, raster PNG succeeds and HTML is rejected.
	s.remoteClient = imgSrv.Client()
	wOK := request(http.MethodPost, "/remote-images", map[string]any{
		"urls": []string{imgSrv.URL + "/ok.png", imgSrv.URL + "/not-image"},
	}, http.StatusOK)
	var okResp struct {
		Images map[string]string `json:"images"`
		Failed int               `json:"failed"`
	}
	if err := json.Unmarshal(wOK.Body.Bytes(), &okResp); err != nil {
		t.Fatal(err)
	}
	gotURI := okResp.Images[imgSrv.URL+"/ok.png"]
	if !strings.HasPrefix(gotURI, "data:image/png;base64,") || okResp.Failed != 1 {
		t.Fatalf("unexpected remote image proxy result: %+v", okResp)
	}

	// Verify GET /messages/{id} re-renders rich styled HTML from raw_blob_sha
	// even if the DB row stored legacy UGCPolicy-stripped body_html.
	rawEML := strings.Join([]string{
		"From: shop@example.org",
		"To: a@example.org",
		"Subject: Rich HTML",
		"Content-Type: text/html; charset=utf-8",
		"",
		`<html><head><style>.btn{background:#10b981;color:#fff}</style></head><body bgcolor="#fafafa"><table width="600"><tr><td style="font-family:Georgia,serif;color:#111"><a class="btn" href="https://example.org/order">View Order</a></td></tr></table></body></html>`,
	}, "\r\n")
	sha, err := blob.Write(s.blobDir, []byte(rawEML))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(t.Context(), `
		INSERT INTO mail_messages (id, account_id, folder, from_addr, to_addrs, subject, snippet, body_plain, body_html, raw_blob_sha, received_at)
		VALUES ('rich-msg', 'a', 'INBOX', 'shop@example.org', ARRAY['a@example.org'], 'Rich HTML', 'View Order', 'View Order', '<p>View Order</p>', $1, NOW())
	`, sha)
	if err != nil {
		t.Fatal(err)
	}
	wMsg := request(http.MethodGet, "/messages/rich-msg", nil, http.StatusOK)
	var detail struct {
		BodyHTML string `json:"body_html"`
	}
	if err := json.Unmarshal(wMsg.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<style>", "font-family:Georgia,serif", `width="600"`, `href="https://example.org/order"`} {
		if !strings.Contains(detail.BodyHTML, want) {
			t.Fatalf("expected raw-blob re-rendered HTML to contain %q, got:\n%s", want, detail.BodyHTML)
		}
	}
}
