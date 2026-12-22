package modules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
)

func (m *Manager) IssueTokenFor(rec *ModuleRecord, u *auth.User) (string, error) {
	if u == nil || rec.Status != "active" {
		return "", fmt.Errorf("unauthorized module request")
	}
	return sdk.IssueModuleTokenEd25519(m.privKey, sdk.ModuleClaims{
		ModuleID: "core", Audience: rec.ID, Subject: u.ID, Role: u.Role, API: rec.ApprovedPermissions.API,
	})
}

func ValidScope(audience, scope string) bool {
	name, ok := strings.CutPrefix(scope, strings.TrimPrefix(audience, "core.")+":")
	return ok && name != "" && !strings.ContainsAny(name, "* \t\n\r")
}

func (m *Manager) ServiceToken(id, audience string, scopes ...string) (string, error) {
	caller, target := m.Get(id), m.Get(audience)
	if caller == nil || caller.Status != "active" || target == nil || target.Status != "active" || id == "core" || id == "core.assistant" {
		return "", ErrInvalid
	}
	if len(scopes) == 0 && id == "core.llm-sorter" && audience == "core.mail" {
		scopes = []string{"mail:read_body"}
	}
	if len(scopes) == 0 {
		return "", ErrInvalid
	}
	for _, scope := range scopes {
		if !ValidScope(audience, scope) || !slices.Contains(caller.ApprovedPermissions.API, scope) {
			return "", ErrInvalid
		}
	}
	now := time.Now().Unix()
	return sdk.IssueModuleTokenEd25519(m.privKey, sdk.ModuleClaims{ModuleID: id, Audience: audience, API: scopes, IssuedAt: now, ExpiresAt: now + 600})
}

func (m *Manager) AssistantToolToken(u *auth.User, audience, scope string) (string, error) {
	target := m.Get(audience)
	if u == nil || u.ID == "" || target == nil || target.Status != "active" || !ValidScope(audience, scope) {
		return "", ErrInvalid
	}
	now := time.Now().Unix()
	return sdk.IssueModuleTokenEd25519(m.privKey, sdk.ModuleClaims{ModuleID: "core.assistant", Audience: audience, Subject: u.ID, Role: u.Role, API: []string{scope}, IssuedAt: now, ExpiresAt: now + 60})
}

func proxyError(w http.ResponseWriter, status int, message string) {
	body, _ := json.Marshal(map[string]string{"error": message})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// IsUIPath identifies the only proxy namespace allowed to execute framed scripts.
func IsUIPath(path string) bool {
	rest, ok := strings.CutPrefix(path, "/m/")
	id, sub, _ := strings.Cut(rest, "/")
	return ok && id != "" && (sub == "ui" || strings.HasPrefix(sub, "ui/"))
}

func SetUIHeaders(h http.Header) {
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'self'; frame-ancestors 'self'")
}

func sanitizeResponse(resp *http.Response, ui bool) error {
	for key := range resp.Header {
		if strings.HasPrefix(strings.ToLower(key), "access-control-") {
			delete(resp.Header, key)
		}
	}
	resp.Header.Del("Set-Cookie")
	resp.Trailer = nil
	resp.Header.Set("X-Content-Type-Options", "nosniff")
	resp.Header.Del("X-Frame-Options")
	if ui {
		SetUIHeaders(resp.Header)
		return nil
	}
	media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || !(media == "application/json" || (strings.HasPrefix(media, "application/") && strings.HasSuffix(media, "+json"))) {
		resp.Header.Set("Content-Security-Policy", "sandbox")
	}
	return nil
}

// ProxyHandler forwards only the authenticated user's signed capabilities.
func (m *Manager) ProxyHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, path, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/m/"), "/")
		rec := m.Get(id)
		if rec == nil {
			proxyError(w, 404, "module not found")
			return
		}
		if rec.Status != "active" {
			proxyError(w, 403, "module pending permission approval or disabled")
			return
		}
		target, err := url.Parse(rec.Endpoint)
		if err != nil {
			proxyError(w, 502, "invalid module endpoint")
			return
		}
		u := auth.UserFromContext(r.Context())
		if strings.HasPrefix(path, "assistant/execute/") || id == "core.accounting" && strings.HasPrefix(path, "pseudonyms/resolve") && (u == nil || u.Role != "admin") {
			proxyError(w, http.StatusForbidden, "insufficient permission")
			return
		}
		token, err := m.IssueTokenFor(rec, u)
		if err != nil {
			proxyError(w, 500, "failed to mint module token")
			return
		}

		transport := m.proxyTransport
		if transport == nil && m.http != nil {
			transport = m.http.Transport
		}
		proxy := httputil.ReverseProxy{
			Transport: transport,
			Rewrite: func(pr *httputil.ProxyRequest) {
				req := pr.Out
				req.URL.Path = "/" + path
				req.URL.RawPath = ""
				pr.SetURL(target)
				q := req.URL.Query()
				q.Del("token")
				req.URL.RawQuery = q.Encode()
				req.Trailer = nil
				for key := range req.Header {
					name := strings.ToLower(key)
					if name == "cookie" || name == "authorization" || name == "proxy-authorization" || strings.HasPrefix(name, "x-homecore-") {
						delete(req.Header, key)
					}
				}
				req.Header.Set(sdk.HeaderModuleToken, token)
			},
			ModifyResponse: func(resp *http.Response) error {
				ui := IsUIPath(r.URL.Path)
				if ui {
					// ReverseProxy appends upstream headers to those from protect.
					w.Header().Del("Content-Security-Policy")
					w.Header().Del("X-Frame-Options")
				}
				return sanitizeResponse(resp, ui)
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				log.Printf("proxy to %s: %v", id, err)
				var netErr net.Error
				if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &netErr) && netErr.Timeout()) {
					proxyError(w, http.StatusGatewayTimeout, "module "+id+" timed out waiting for a response")
					return
				}
				proxyError(w, http.StatusBadGateway, "module "+id+" unreachable")
			},
		}
		proxy.ServeHTTP(w, r)
	})
}
