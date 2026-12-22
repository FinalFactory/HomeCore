package sdk

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	HeaderModuleToken = "X-HomeCore-Module-Token"
	HeaderUserID      = "X-HomeCore-User-ID"
	HeaderUserRole    = "X-HomeCore-User-Role"
)

type claimsCtxKey struct{}

// ModuleClaims represents the least-privilege permissions and verified caller context granted by Core.
type ModuleClaims struct {
	ModuleID  string   `json:"mod"`
	Audience  string   `json:"aud,omitempty"` // Target module ID
	Subject   string   `json:"sub,omitempty"` // Authenticated user ID (when proxied on behalf of a user)
	Role      string   `json:"role,omitempty"`
	API       []string `json:"api,omitempty"`
	Subscribe []string `json:"sub_ev,omitempty"`
	Publish   []string `json:"pub_ev,omitempty"`
	IssuedAt  int64    `json:"iat"`
	ExpiresAt int64    `json:"exp"`
}

func (c ModuleClaims) HasAPI(perm string) bool {
	return slices.Contains(c.API, perm) || slices.Contains(c.API, "*")
}

func (c ModuleClaims) CanPublish(subject string) bool {
	return matchSubject(c.Publish, subject)
}

func (c ModuleClaims) CanSubscribe(subject string) bool {
	return matchSubject(c.Subscribe, subject)
}

func (c ModuleClaims) IsAdmin() bool {
	return c.Role == "admin"
}

// matchSubject follows NATS wildcard semantics:
// '*' matches exactly one dot-separated token; '>' matches one or more trailing tokens.
func matchSubject(allowed []string, subject string) bool {
	subTokens := strings.Split(subject, ".")
	for _, pattern := range allowed {
		if pattern == subject || pattern == ">" {
			return true
		}
		patTokens := strings.Split(pattern, ".")
		if matchTokens(patTokens, subTokens) {
			return true
		}
	}
	return false
}

func matchTokens(pat, sub []string) bool {
	for i := 0; i < len(pat); i++ {
		if pat[i] == ">" {
			return i < len(sub) // '>' matches one or more trailing tokens
		}
		if i >= len(sub) {
			return false
		}
		if pat[i] != "*" && pat[i] != sub[i] {
			return false
		}
	}
	return len(pat) == len(sub)
}

// IssueModuleTokenEd25519 signs a compact Ed25519 capability token (preferred for production).
func IssueModuleTokenEd25519(priv ed25519.PrivateKey, claims ModuleClaims) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("invalid ed25519 private key")
	}
	now := time.Now().Unix()
	if claims.IssuedAt == 0 {
		claims.IssuedAt = now
	}
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = now + 15*60
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := ed25519.Sign(priv, []byte("ed25519."+payload))
	return "v2." + payload + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}

// VerifyModuleTokenEd25519 verifies an Ed25519 capability token and optional expected audience.
func VerifyModuleTokenEd25519(pub ed25519.PublicKey, token string, expectedAudience string) (*ModuleClaims, error) {
	if len(pub) != ed25519.PublicKeySize {
		return nil, errors.New("invalid ed25519 public key")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != "v2" {
		return nil, errors.New("malformed ed25519 module token")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !ed25519.Verify(pub, []byte("ed25519."+parts[1]), sig) {
		return nil, errors.New("invalid module token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.New("invalid module token encoding")
	}
	var claims ModuleClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, errors.New("invalid module token payload")
	}
	now := time.Now().Unix()
	if claims.IssuedAt > now+60 {
		return nil, errors.New("module token issued in the future")
	}
	if now > claims.ExpiresAt {
		return nil, errors.New("module token expired")
	}
	if expectedAudience != "" && claims.Audience != expectedAudience {
		return nil, fmt.Errorf("module token audience mismatch: got %q, want %q", claims.Audience, expectedAudience)
	}
	return &claims, nil
}

// IssueModuleToken signs an HMAC-SHA256 token (kept for legacy compatibility in tests).
func IssueModuleToken(secret []byte, claims ModuleClaims) (string, error) {
	if len(secret) < 16 {
		return "", errors.New("token secret must be at least 16 bytes")
	}
	now := time.Now().Unix()
	if claims.IssuedAt == 0 {
		claims.IssuedAt = now
	}
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = now + 24*3600
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := signHMAC(secret, payload)
	return payload + "." + sig, nil
}

// VerifyModuleToken verifies an HMAC-SHA256 token.
func VerifyModuleToken(secret []byte, token string) (*ModuleClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return nil, errors.New("malformed module token")
	}
	expected := signHMAC(secret, parts[0])
	if !hmac.Equal([]byte(parts[1]), []byte(expected)) {
		return nil, errors.New("invalid module token signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, errors.New("invalid module token encoding")
	}
	var claims ModuleClaims
	if err := json.Unmarshal(raw, &claims); err != nil {
		return nil, errors.New("invalid module token payload")
	}
	now := time.Now().Unix()
	if claims.IssuedAt > now+60 {
		return nil, errors.New("module token issued in the future")
	}
	if now > claims.ExpiresAt {
		return nil, errors.New("module token expired")
	}
	return &claims, nil
}

func signHMAC(secret []byte, data string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// PublicKeyProvider resolves Core's Ed25519 public key (from static config or Core's /api/auth/module-pubkey).
type PublicKeyProvider struct {
	mu      sync.RWMutex
	pub     ed25519.PublicKey
	coreURL string
	client  *http.Client
}

func NewStaticKeyProvider(pub ed25519.PublicKey) *PublicKeyProvider {
	return &PublicKeyProvider{pub: pub}
}

func NewCoreKeyProvider(coreURL string, staticPub ed25519.PublicKey) *PublicKeyProvider {
	return &PublicKeyProvider{
		pub:     staticPub,
		coreURL: strings.TrimRight(coreURL, "/"),
		client:  &http.Client{Timeout: 3 * time.Second},
	}
}

func (p *PublicKeyProvider) Get(ctx context.Context) (ed25519.PublicKey, error) {
	p.mu.RLock()
	pub := p.pub
	p.mu.RUnlock()
	if len(pub) == ed25519.PublicKeySize {
		return pub, nil
	}
	return p.Refresh(ctx)
}

func (p *PublicKeyProvider) Refresh(ctx context.Context) (ed25519.PublicKey, error) {
	if p.coreURL == "" {
		return nil, errors.New("no ed25519 public key configured and no core URL set")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.coreURL+"/api/auth/module-pubkey", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch module pubkey: HTTP %d", resp.StatusCode)
	}
	var body struct {
		PublicKey string `json:"public_key"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	pub, err := DecodePublicKey(body.PublicKey)
	if err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.pub = pub
	p.mu.Unlock()
	return pub, nil
}

// RequireModuleEd25519 wraps module HTTP routes (except /healthz) to enforce Core-signed Ed25519 tokens.
func RequireModuleEd25519(keys *PublicKeyProvider, expectedAudience string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/healthz" && r.Header.Get(HeaderModuleToken) == "" {
			next.ServeHTTP(w, r)
			return
		}
		tok := r.Header.Get(HeaderModuleToken)
		if tok == "" {
			http.Error(w, `{"error":"missing module token"}`, http.StatusUnauthorized)
			return
		}
		pub, err := keys.Get(r.Context())
		if err != nil {
			http.Error(w, `{"error":"module token key unavailable"}`, http.StatusServiceUnavailable)
			return
		}
		claims, err := VerifyModuleTokenEd25519(pub, tok, expectedAudience)
		if err != nil {
			// Try one key refresh in case Core restarted with a rotated key.
			if fresh, rerr := keys.Refresh(r.Context()); rerr == nil {
				claims, err = VerifyModuleTokenEd25519(fresh, tok, expectedAudience)
			}
		}
		if err != nil {
			http.Error(w, `{"error":"invalid module token"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey{}, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ServiceRoutes restricts signed service callers to explicit method, route and scope triples.
// Mount it inside RequireModuleEd25519 so user sessions retain the normal module UI.
func ServiceRoutes(mux *http.ServeMux, scopes map[string]string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if claims := ClaimsFromContext(r.Context()); claims != nil && claims.ModuleID != "core" {
			_, pattern := mux.Handler(r)
			scope := scopes[pattern]
			if scope == "" || !strings.HasPrefix(pattern, r.Method+" ") || !slices.Contains(claims.API, scope) {
				http.Error(w, "insufficient permission", http.StatusForbidden)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

func ClaimsFromContext(ctx context.Context) *ModuleClaims {
	c, _ := ctx.Value(claimsCtxKey{}).(*ModuleClaims)
	return c
}

// RequireModuleAuth validates an HMAC capability token (legacy helper).
func RequireModuleAuth(secret []byte, requiredPerm string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get(HeaderModuleToken)
		if tok == "" {
			http.Error(w, `{"error":"missing module token"}`, http.StatusUnauthorized)
			return
		}
		claims, err := VerifyModuleToken(secret, tok)
		if err != nil {
			http.Error(w, `{"error":"invalid module token"}`, http.StatusUnauthorized)
			return
		}
		if requiredPerm != "" && !claims.HasAPI(requiredPerm) {
			http.Error(w, `{"error":"insufficient module permission"}`, http.StatusForbidden)
			return
		}
		ctx := context.WithValue(r.Context(), claimsCtxKey{}, claims)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
