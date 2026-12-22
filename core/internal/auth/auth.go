package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/argon2"
)

var (
	ErrSetupComplete = errors.New("setup already completed")
	ErrInvalidUser   = errors.New("username must be >=2 chars and password >=8 chars")
	ErrCredentials   = errors.New("invalid credentials")
	passwordSlots    = make(chan struct{}, 4)
)

const sessionCookieName = "homecore_session"

type ctxKey string

const userCtxKey ctxKey = "homecore_user"

type User struct {
	ID          string    `json:"id"`
	Username    string    `json:"username"`
	DisplayName string    `json:"display_name"`
	Role        string    `json:"role"`
	CreatedAt   time.Time `json:"created_at"`
}

type Service struct {
	db *pgxpool.Pool
}

func NewService(db *pgxpool.Pool) *Service {
	return &Service{db: db}
}

func (s *Service) NeedsSetup(ctx context.Context) (bool, error) {
	var count int
	if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM users`).Scan(&count); err != nil {
		return false, err
	}
	return count == 0, nil
}

type userStore interface {
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func (s *Service) Setup(ctx context.Context, username, displayName, password string) (string, *User, error) {
	var user *User
	var token string
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(77112233)"); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRow(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return ErrSetupComplete
		}
		var err error
		user, err = createUser(ctx, tx, username, displayName, password, "admin")
		if err != nil {
			return err
		}
		token, err = createSession(ctx, tx, user.ID, "setup-web")
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return token, user, nil
}

func (s *Service) CreateUser(ctx context.Context, username, displayName, password, role string) (*User, error) {
	return createUser(ctx, s.db, username, displayName, password, role)
}

func createUser(ctx context.Context, store userStore, username, displayName, password, role string) (*User, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	if len(username) < 2 || len(password) < 8 {
		return nil, ErrInvalidUser
	}
	if displayName == "" {
		displayName = username
	}
	if role == "" {
		role = "member"
	}
	hash, err := HashPassword(password)
	if err != nil {
		return nil, err
	}
	u := &User{
		ID:          uuid.NewString(),
		Username:    username,
		DisplayName: displayName,
		Role:        role,
	}
	err = store.QueryRow(ctx,
		`INSERT INTO users (id, username, display_name, password_hash, role)
		 VALUES ($1, $2, $3, $4, $5) RETURNING created_at`,
		u.ID, u.Username, u.DisplayName, hash, u.Role,
	).Scan(&u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (s *Service) Authenticate(ctx context.Context, username, password, deviceName string) (string, *User, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	var u User
	var hash string
	err := s.db.QueryRow(ctx,
		`SELECT id, username, display_name, role, password_hash, created_at FROM users WHERE username = $1`,
		username,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &hash, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		// Valid encoding with a fixed 16-byte salt and a dummy 32-byte digest.
		VerifyPassword(password, "argon2id$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
		return "", nil, ErrCredentials
	}
	if err != nil {
		return "", nil, err
	}
	if !VerifyPassword(password, hash) {
		return "", nil, ErrCredentials
	}
	tok, err := createSession(ctx, s.db, u.ID, deviceName)
	if err != nil {
		return "", nil, err
	}
	return tok, &u, nil
}

func createSession(ctx context.Context, store userStore, userID, deviceName string) (string, error) {
	rawTok, err := generateToken()
	if err != nil {
		return "", err
	}
	if deviceName = cleanDeviceName(deviceName); deviceName == "" {
		deviceName = "web"
	}
	expires := time.Now().UTC().Add(30 * 24 * time.Hour)
	_, err = store.Exec(ctx,
		`INSERT INTO sessions (id, token_hash, user_id, device_name, expires_at) VALUES ($1, $2, $3, $4, $5)`,
		uuid.NewString(), hashToken(rawTok), userID, deviceName, expires,
	)
	if err != nil {
		return "", err
	}
	return rawTok, nil
}

func (s *Service) ResolveToken(ctx context.Context, rawToken string) (*User, error) {
	if rawToken == "" {
		return nil, ErrCredentials
	}
	var u User
	err := s.db.QueryRow(ctx,
		`SELECT u.id, u.username, u.display_name, u.role, u.created_at
		 FROM sessions s
		 JOIN users u ON u.id = s.user_id
		 WHERE s.token_hash = $1 AND s.expires_at > NOW()`,
		hashToken(rawToken),
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrCredentials
	}
	if err != nil {
		log.Printf("resolve session: %v", err)
		return nil, err
	}
	return &u, nil
}

func (s *Service) RevokeToken(ctx context.Context, rawToken string) error {
	if rawToken == "" {
		return nil
	}
	_, err := s.db.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, hashToken(rawToken))
	return err
}

func ExtractToken(r *http.Request) string {
	if hdr := r.Header.Get("Authorization"); strings.HasPrefix(hdr, "Bearer ") {
		return strings.TrimPrefix(hdr, "Bearer ")
	}
	if c, err := r.Cookie(sessionCookieName); err == nil {
		return c.Value
	}
	return ""
}

func SetSessionCookie(w http.ResponseWriter, secure bool, token string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   secure,
		MaxAge:   30 * 24 * 3600,
	})
}

func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		MaxAge:   -1,
	})
}

func (s *Service) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, err := s.ResolveToken(r.Context(), ExtractToken(r))
		if err != nil {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func ContextWithUser(ctx context.Context, u *User) context.Context {
	return context.WithValue(ctx, userCtxKey, u)
}

func UserFromContext(ctx context.Context) *User {
	u, _ := ctx.Value(userCtxKey).(*User)
	return u
}

func (s *Service) CleanupSessions(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if _, err := s.db.Exec(ctx, "DELETE FROM sessions WHERE expires_at <= NOW()"); err != nil && ctx.Err() == nil {
			log.Printf("clean expired sessions: %v", err)
		}
		if _, err := s.db.Exec(ctx, "DELETE FROM pairing_codes WHERE expires_at <= NOW()"); err != nil && ctx.Err() == nil {
			log.Printf("clean expired pairing codes: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func passwordHash(password string, salt []byte) []byte {
	passwordSlots <- struct{}{}
	defer func() { <-passwordSlots }()
	return argon2.IDKey([]byte(password), salt, 2, 64*1024, 4, 32)
}

func HashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	hash := passwordHash(password, salt)
	return fmt.Sprintf("argon2id$%s$%s",
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

func VerifyPassword(password, encoded string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 3 || parts[0] != "argon2id" {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	if len(salt) != 16 || len(expected) != 32 {
		return false
	}
	got := passwordHash(password, salt)
	return subtle.ConstantTimeCompare(got, expected) == 1
}

func generateToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}
