package server

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/modules"
	sdk "github.com/homecore/homecore/sdk/go"
)

const (
	authLimit = 4 << 10
	apiLimit  = 64 << 10
)

func (s *Server) protect(next http.Handler) http.Handler {
	csrf := http.NewCrossOriginProtection()
	for _, origin := range s.cfg.AllowedOrigins {
		if err := csrf.AddTrustedOrigin(origin); err != nil {
			panic(err)
		}
	}
	protected := csrf.Handler(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if modules.IsUIPath(r.URL.Path) {
			modules.SetUIHeaders(h)
		}
		if s.cfg.IsHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		h.Add("Vary", "Origin")
		if !s.cfg.AllowOrigin(r) {
			writeErr(w, 403, "origin denied")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && slices.Contains(s.cfg.AllowedOrigins, origin) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		protected.ServeHTTP(w, r)
	})
}

func admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := auth.UserFromContext(r.Context()); u == nil || u.Role != "admin" {
			writeErr(w, 403, "admin required")
			return
		}
		next(w, r)
	}
}

func internalError(w http.ResponseWriter, err error) {
	if errors.Is(err, context.Canceled) {
		return
	}
	log.Printf("core request failed: %v", err)
	writeErr(w, 500, "internal server error")
}

func (s *Server) handlePublicKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, 200, map[string]string{"public_key": sdk.EncodePublicKey(s.cfg.TokenPublicKey)})
}

func (s *Server) handleServiceToken(w http.ResponseWriter, r *http.Request) {
	secret, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || s.cfg.InternalSecret == "" || subtle.ConstantTimeCompare([]byte(secret), []byte(s.cfg.InternalSecret)) != 1 {
		writeErr(w, 401, "unauthorized")
		return
	}
	var req struct {
		ModuleID string   `json:"module_id"`
		Scopes   []string `json:"scopes"`
		Audience string   `json:"audience"`
	}
	if sdk.DecodeJSON(w, r, apiLimit, &req) != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	token, err := s.modMgr.ServiceToken(req.ModuleID, req.Audience, req.Scopes...)
	if errors.Is(err, modules.ErrInvalid) {
		writeErr(w, 403, "service permission denied")
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]string{"token": token})
}

// Limit attempts in a one-minute window. Bound memory even with random names.
type loginLimiter struct {
	mu       sync.Mutex
	reset    time.Time
	attempts map[string]int
}

func (l *loginLimiter) allow(remote, username string) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip, user := "ip:"+host, "user:"+strings.ToLower(strings.TrimSpace(username))
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); !now.Before(l.reset) {
		l.reset = now.Add(time.Minute)
		l.attempts = make(map[string]int)
	}
	if len(l.attempts) >= 16384 || l.attempts[ip] >= 30 {
		return false
	}
	l.attempts[ip]++
	if l.attempts[user] >= 5 {
		return false
	}
	l.attempts[user]++
	return true
}

func (l *loginLimiter) allowIP(remote, bucket string, limit int) bool {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	key := bucket + ":" + host
	l.mu.Lock()
	defer l.mu.Unlock()
	if now := time.Now(); !now.Before(l.reset) {
		l.reset = now.Add(time.Minute)
		l.attempts = make(map[string]int)
	}
	if len(l.attempts) >= 16384 || l.attempts[key] >= limit {
		return false
	}
	l.attempts[key]++
	return true
}
