package api

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/homecore/homecore/modules/mail/internal/htmlsafe"
	sdk "github.com/homecore/homecore/sdk/go"
)

const (
	maxRemoteURLs        = 60
	maxRemoteURLLen      = 2048
	maxRemoteImageBytes  = 5 << 20
	maxRemoteTotalBytes  = 20 << 20
	remoteFetchTimeout   = 12 * time.Second
	remoteMaxConcurrency = 6
	remoteMaxRedirects   = 5
)

var nonPublicPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT / Tailscale
	netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
	netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
	netip.MustParsePrefix("198.18.0.0/15"),   // Benchmarking
	netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
	netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
	netip.MustParsePrefix("240.0.0.0/4"),     // Reserved
	netip.MustParsePrefix("255.255.255.255/32"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func isPublicIP(raw net.IP) bool {
	addr, ok := netip.AddrFromSlice(raw)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	for _, p := range nonPublicPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

func validateRemoteImageURL(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxRemoteURLLen {
		return nil, errors.New("invalid url")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, errors.New("unsupported scheme")
	}
	host := u.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".local") || strings.HasSuffix(strings.ToLower(host), ".internal") {
		return nil, errors.New("disallowed host")
	}
	if ip := net.ParseIP(host); ip != nil && !isPublicIP(ip) {
		return nil, errors.New("private ip")
	}
	return u, nil
}

func newSafeRemoteImageClient() *http.Client {
	dialer := &net.Dialer{Timeout: 6 * time.Second, KeepAlive: 15 * time.Second}
	transport := &http.Transport{
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12},
		MaxIdleConns:          16,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   6 * time.Second,
		ResponseHeaderTimeout: 8 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ipAddr := range ips {
				if !isPublicIP(ipAddr.IP) {
					return nil, errors.New("blocked non-public address")
				}
			}
			for _, ipAddr := range ips {
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr != nil {
				return nil, lastErr
			}
			return nil, errors.New("no public ip resolved")
		},
	}
	return &http.Client{
		Transport: transport,
		Timeout:   remoteFetchTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= remoteMaxRedirects {
				return errors.New("too many redirects")
			}
			if _, err := validateRemoteImageURL(req.URL.String()); err != nil {
				return err
			}
			return nil
		},
	}
}

func (s *Server) remoteImageClient() *http.Client {
	if s.remoteClient != nil {
		return s.remoteClient
	}
	return defaultRemoteImageClient
}

var defaultRemoteImageClient = newSafeRemoteImageClient()

func (s *Server) handleRemoteImages(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URLs []string `json:"urls"`
	}
	if err := sdk.DecodeJSON(w, r, 256<<10, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	seen := make(map[string]struct{}, len(req.URLs))
	urls := make([]string, 0, min(len(req.URLs), maxRemoteURLs))
	for _, raw := range req.URLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		urls = append(urls, trimmed)
		if len(urls) >= maxRemoteURLs {
			break
		}
	}

	ctx, cancel := context.WithTimeout(r.Context(), remoteFetchTimeout+2*time.Second)
	defer cancel()

	client := s.remoteImageClient()
	validateURL := s.remoteClient == nil
	images := make(map[string]string, len(urls))
	var mu sync.Mutex
	var failed atomic.Int32
	var totalBytes atomic.Int64

	sem := make(chan struct{}, remoteMaxConcurrency)
	var wg sync.WaitGroup
	for _, target := range urls {
		wg.Add(1)
		go func(rawURL string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				failed.Add(1)
				return
			}
			if validateURL {
				if _, err := validateRemoteImageURL(rawURL); err != nil {
					failed.Add(1)
					return
				}
			}
			dataURI, n, ok := fetchRemoteImage(ctx, client, rawURL, &totalBytes)
			if !ok || n == 0 {
				failed.Add(1)
				return
			}
			mu.Lock()
			images[rawURL] = dataURI
			mu.Unlock()
		}(target)
	}
	wg.Wait()

	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"images": images,
		"failed": failed.Load(),
	})
}

func fetchRemoteImage(ctx context.Context, client *http.Client, rawURL string, totalBytes *atomic.Int64) (string, int, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", 0, false
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (compatible; HomeCoreMail/1.0)")
	req.Header.Set("Accept", "image/avif,image/webp,image/png,image/jpeg,image/gif,*/*;q=0.5")

	resp, err := client.Do(req)
	if err != nil {
		return "", 0, false
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", 0, false
	}

	remaining := maxRemoteTotalBytes - totalBytes.Load()
	if remaining <= 0 {
		return "", 0, false
	}
	limit := min(int64(maxRemoteImageBytes), remaining)
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(body) == 0 || int64(len(body)) > limit {
		return "", 0, false
	}

	ct := resp.Header.Get("Content-Type")
	media, _, _ := mime.ParseMediaType(ct)
	media = strings.ToLower(strings.TrimSpace(media))
	if media == "" || media == "application/octet-stream" || !strings.HasPrefix(media, "image/") {
		media = http.DetectContentType(body)
	}
	dataURI, ok := htmlsafe.SafeImageDataURI(media, body)
	if !ok {
		return "", 0, false
	}
	if totalBytes.Add(int64(len(body))) > maxRemoteTotalBytes {
		return "", 0, false
	}
	return dataURI, len(body), true
}
