package sdk

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	HeaderModuleToken = "X-HomeCore-Module-Token"
	HeaderUserID      = "X-HomeCore-User-ID"
	HeaderUserRole    = "X-HomeCore-User-Role"
)

// ModuleClaims represents the least-privilege permissions granted to a module.
type ModuleClaims struct {
	ModuleID  string   `json:"mod"`
	API       []string `json:"api,omitempty"`
	Subscribe []string `json:"sub,omitempty"`
	Publish   []string `json:"pub,omitempty"`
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

func matchSubject(allowed []string, subject string) bool {
	for _, pattern := range allowed {
		if pattern == subject || pattern == ">" || pattern == "*" {
			return true
		}
		if strings.HasSuffix(pattern, ".*") {
			prefix := strings.TrimSuffix(pattern, "*")
			if strings.HasPrefix(subject, prefix) {
				return true
			}
		}
	}
	return false
}

// IssueModuleToken signs a compact HMAC-SHA256 capability token for a module.
func IssueModuleToken(secret []byte, claims ModuleClaims) (string, error) {
	if len(secret) < 16 {
		return "", errors.New("token secret must be at least 16 bytes")
	}
	if claims.IssuedAt == 0 {
		claims.IssuedAt = time.Now().Unix()
	}
	if claims.ExpiresAt == 0 {
		claims.ExpiresAt = time.Now().Add(24 * time.Hour).Unix()
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(raw)
	sig := signHMAC(secret, payload)
	return payload + "." + sig, nil
}

// VerifyModuleToken verifies signature and expiration of a module capability token.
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
	if time.Now().Unix() > claims.ExpiresAt {
		return nil, errors.New("module token expired")
	}
	return &claims, nil
}

func signHMAC(secret []byte, data string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(data))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// RequireModuleAuth validates the Core-issued capability token on incoming module requests.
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
		next.ServeHTTP(w, r)
	})
}
