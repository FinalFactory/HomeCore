package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrUserExists         = errors.New("username already exists")
	ErrPasskeyNotFound    = errors.New("passkey not found")
	ErrInvalidChallenge   = errors.New("passkey ceremony expired or invalid")
	ErrInvalidRecovery    = errors.New("recovery token is invalid or expired")
	ErrLockoutPrevented   = errors.New("cannot remove your only sign-in method")
	ErrInvalidDisplayName = errors.New("display name must be between 2 and 80 characters")
	slugUnsafePattern     = regexp.MustCompile(`[^a-z0-9-]+`)
)

type PasskeyInfo struct {
	ID         string     `json:"id"` // base64url encoded credential ID
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type UserSummary struct {
	ID           string    `json:"id"`
	Username     string    `json:"username"`
	DisplayName  string    `json:"display_name"`
	Role         string    `json:"role"`
	HasPassword  bool      `json:"has_password"`
	PasskeyCount int       `json:"passkey_count"`
	CreatedAt    time.Time `json:"created_at"`
}

type webAuthnUser struct {
	id          string
	username    string
	displayName string
	creds       []webauthn.Credential
}

func (u *webAuthnUser) WebAuthnID() []byte                         { return []byte(u.id) }
func (u *webAuthnUser) WebAuthnName() string                       { return u.username }
func (u *webAuthnUser) WebAuthnDisplayName() string                { return u.displayName }
func (u *webAuthnUser) WebAuthnCredentials() []webauthn.Credential { return u.creds }

type ceremonyEntry struct {
	kind        string // setup | login | register | recovery
	session     webauthn.SessionData
	userID      string
	username    string
	displayName string
	expiresAt   time.Time
}

type ChallengeStore struct {
	mu      sync.Mutex
	entries map[string]ceremonyEntry
}

func NewChallengeStore() *ChallengeStore {
	return &ChallengeStore{entries: make(map[string]ceremonyEntry)}
}

func (c *ChallengeStore) Put(e ceremonyEntry) (string, error) {
	id, err := generateToken()
	if err != nil {
		return "", err
	}
	now := time.Now()
	e.expiresAt = now.Add(5 * time.Minute)

	c.mu.Lock()
	defer c.mu.Unlock()
	for k, v := range c.entries {
		if now.After(v.expiresAt) {
			delete(c.entries, k)
		}
	}
	if len(c.entries) >= 512 {
		// Evict oldest expired/random entry to bound memory.
		for k := range c.entries {
			delete(c.entries, k)
			break
		}
	}
	c.entries[id] = e
	return id, nil
}

func (c *ChallengeStore) Take(id, expectedKind string) (ceremonyEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok {
		return ceremonyEntry{}, false
	}
	delete(c.entries, id)
	if time.Now().After(e.expiresAt) || e.kind != expectedKind {
		return ceremonyEntry{}, false
	}
	return e, true
}

func DeriveUsernameFromDisplayName(displayName string) string {
	s := strings.ToLower(strings.TrimSpace(displayName))
	repl := strings.NewReplacer(
		"ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss",
		" ", "-", "_", "-", ".", "-",
	)
	s = repl.Replace(s)
	s = slugUnsafePattern.ReplaceAllString(s, "")
	s = strings.Trim(s, "-")
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	if len(s) > 32 {
		s = strings.TrimRight(s[:32], "-")
	}
	if len(s) < 2 {
		return "admin"
	}
	return s
}

// NewWebAuthnForRequest builds a WebAuthn Relying Party config scoped to the
// current verified request host and allowed origins.
func NewWebAuthnForRequest(r *http.Request, isHTTPS bool, allowedOrigins []string) (*webauthn.WebAuthn, error) {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return nil, errors.New("missing Host header")
	}
	rpID := host
	if h, _, err := net.SplitHostPort(host); err == nil {
		rpID = h
	}
	rpID = strings.Trim(strings.ToLower(rpID), "[]")
	if (rpID == "" || net.ParseIP(rpID) != nil) && len(allowedOrigins) > 0 {
		if u, err := url.Parse(allowedOrigins[0]); err == nil && u.Hostname() != "" {
			rpID = strings.ToLower(u.Hostname())
			host = u.Host
		}
	}
	if rpID == "" {
		return nil, errors.New("invalid Host header")
	}

	scheme := "http"
	if isHTTPS {
		scheme = "https"
	}
	origins := []string{scheme + "://" + host}
	for _, o := range allowedOrigins {
		u, err := url.Parse(o)
		if err != nil {
			continue
		}
		oh := strings.ToLower(u.Hostname())
		if oh == rpID || strings.HasSuffix(oh, "."+rpID) {
			if o != origins[0] {
				origins = append(origins, o)
			}
		}
	}

	return webauthn.New(&webauthn.Config{
		RPID:                              rpID,
		RPDisplayName:                     "HomeCore",
		RPOrigins:                         origins,
		RPTopOriginVerificationMode:       protocol.TopOriginAutoVerificationMode,
		ExtensionsUnsolicitedOutputPolicy: protocol.UnsolicitedOutputPolicyIgnore,
	})
}

func passkeyRegistrationOptions() []webauthn.RegistrationOption {
	return []webauthn.RegistrationOption{
		webauthn.WithAuthenticatorSelection(protocol.AuthenticatorSelection{
			ResidentKey:        protocol.ResidentKeyRequirementRequired,
			RequireResidentKey: protocol.ResidentKeyRequired(),
			UserVerification:   protocol.VerificationPreferred,
		}),
	}
}

func (s *Service) HasAnyPasskeys(ctx context.Context) (bool, error) {
	var exists bool
	if err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM webauthn_credentials)`).Scan(&exists); err != nil {
		return false, err
	}
	return exists, nil
}

func (s *Service) loadUserCredentials(ctx context.Context, userID string) ([]webauthn.Credential, error) {
	rows, err := s.db.Query(ctx, `SELECT credential_json FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var creds []webauthn.Credential
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var cred webauthn.Credential
		if err := json.Unmarshal(raw, &cred); err != nil {
			return nil, err
		}
		creds = append(creds, cred)
	}
	return creds, rows.Err()
}

func (s *Service) BeginPasskeySetup(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, displayName string) (string, *protocol.CredentialCreation, error) {
	displayName = strings.TrimSpace(displayName)
	if len(displayName) < 2 || len(displayName) > 80 {
		return "", nil, ErrInvalidDisplayName
	}
	needsSetup, err := s.NeedsSetup(ctx)
	if err != nil {
		return "", nil, err
	}
	if !needsSetup {
		return "", nil, ErrSetupComplete
	}
	userID := uuid.NewString()
	username := DeriveUsernameFromDisplayName(displayName)
	wu := &webAuthnUser{id: userID, username: username, displayName: displayName}
	options, session, err := wa.BeginRegistration(wu, passkeyRegistrationOptions()...)
	if err != nil {
		return "", nil, err
	}
	cid, err := store.Put(ceremonyEntry{
		kind:        "setup",
		session:     *session,
		userID:      userID,
		username:    username,
		displayName: displayName,
	})
	if err != nil {
		return "", nil, err
	}
	return cid, options, nil
}

func (s *Service) FinishPasskeySetup(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, challengeID, passkeyName string, rawCred json.RawMessage) (string, *User, error) {
	entry, ok := store.Take(challengeID, "setup")
	if !ok {
		return "", nil, ErrInvalidChallenge
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(rawCred))
	if err != nil {
		return "", nil, fmt.Errorf("invalid passkey response: %w", err)
	}
	wu := &webAuthnUser{id: entry.userID, username: entry.username, displayName: entry.displayName}
	cred, err := wa.CreateCredential(wu, entry.session, parsed)
	if err != nil {
		return "", nil, fmt.Errorf("verify passkey: %w", err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return "", nil, err
	}
	passkeyName = strings.TrimSpace(passkeyName)
	if passkeyName == "" {
		passkeyName = "Primary Passkey"
	}
	if len(passkeyName) > 80 {
		passkeyName = passkeyName[:80]
	}

	var user *User
	var token string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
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
		u := &User{
			ID:          entry.userID,
			Username:    entry.username,
			DisplayName: entry.displayName,
			Role:        "admin",
		}
		if err := tx.QueryRow(ctx,
			`INSERT INTO users (id, username, display_name, password_hash, role)
			 VALUES ($1, $2, $3, '', 'admin') RETURNING created_at`,
			u.ID, u.Username, u.DisplayName,
		).Scan(&u.CreatedAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO webauthn_credentials (id, user_id, name, credential_json) VALUES ($1, $2, $3, $4)`,
			cred.ID, u.ID, passkeyName, credJSON,
		); err != nil {
			return err
		}
		user = u
		token, err = createSession(ctx, tx, u.ID, "setup-passkey")
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return token, user, nil
}

func (s *Service) BeginPasskeyLogin(wa *webauthn.WebAuthn, store *ChallengeStore) (string, *protocol.CredentialAssertion, error) {
	options, session, err := wa.BeginDiscoverableLogin()
	if err != nil {
		return "", nil, err
	}
	cid, err := store.Put(ceremonyEntry{
		kind:    "login",
		session: *session,
	})
	if err != nil {
		return "", nil, err
	}
	return cid, options, nil
}

func (s *Service) FinishPasskeyLogin(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, challengeID, deviceName string, rawCred json.RawMessage) (string, *User, error) {
	entry, ok := store.Take(challengeID, "login")
	if !ok {
		return "", nil, ErrInvalidChallenge
	}
	parsed, err := protocol.ParseCredentialRequestResponseBody(bytes.NewReader(rawCred))
	if err != nil {
		return "", nil, ErrCredentials
	}

	var resolvedUser *User
	handler := func(rawID, userHandle []byte) (webauthn.User, error) {
		var u User
		if len(userHandle) > 0 {
			err := s.db.QueryRow(ctx,
				`SELECT id, username, display_name, role, created_at FROM users WHERE id = $1`,
				string(userHandle),
			).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
			if err != nil {
				return nil, ErrCredentials
			}
		} else {
			err := s.db.QueryRow(ctx,
				`SELECT u.id, u.username, u.display_name, u.role, u.created_at
				 FROM webauthn_credentials c JOIN users u ON u.id = c.user_id
				 WHERE c.id = $1`,
				rawID,
			).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
			if err != nil {
				return nil, ErrCredentials
			}
		}
		creds, err := s.loadUserCredentials(ctx, u.ID)
		if err != nil || len(creds) == 0 {
			return nil, ErrCredentials
		}
		resolvedUser = &u
		return &webAuthnUser{id: u.ID, username: u.Username, displayName: u.DisplayName, creds: creds}, nil
	}

	_, cred, err := wa.ValidatePasskeyLogin(handler, entry.session, parsed)
	if err != nil || resolvedUser == nil {
		return "", nil, ErrCredentials
	}
	if credJSON, err := json.Marshal(cred); err == nil {
		_, _ = s.db.Exec(ctx,
			`UPDATE webauthn_credentials SET credential_json = $1, last_used_at = NOW() WHERE id = $2`,
			credJSON, cred.ID,
		)
	}
	if deviceName == "" {
		deviceName = "web-passkey"
	}
	tok, err := createSession(ctx, s.db, resolvedUser.ID, deviceName)
	if err != nil {
		return "", nil, err
	}
	return tok, resolvedUser, nil
}

func (s *Service) ListPasskeys(ctx context.Context, userID string) ([]PasskeyInfo, bool, error) {
	var hasPassword bool
	if err := s.db.QueryRow(ctx, `SELECT password_hash <> '' FROM users WHERE id = $1`, userID).Scan(&hasPassword); err != nil {
		return nil, false, err
	}
	rows, err := s.db.Query(ctx,
		`SELECT id, name, created_at, last_used_at FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at ASC`,
		userID,
	)
	if err != nil {
		return nil, false, err
	}
	defer rows.Close()
	out := make([]PasskeyInfo, 0)
	for rows.Next() {
		var rawID []byte
		var info PasskeyInfo
		if err := rows.Scan(&rawID, &info.Name, &info.CreatedAt, &info.LastUsedAt); err != nil {
			return nil, false, err
		}
		info.ID = base64.RawURLEncoding.EncodeToString(rawID)
		out = append(out, info)
	}
	return out, hasPassword, rows.Err()
}

func (s *Service) BeginAddPasskey(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, user *User) (string, *protocol.CredentialCreation, error) {
	creds, err := s.loadUserCredentials(ctx, user.ID)
	if err != nil {
		return "", nil, err
	}
	wu := &webAuthnUser{id: user.ID, username: user.Username, displayName: user.DisplayName, creds: creds}
	exclude := make([]protocol.CredentialDescriptor, 0, len(creds))
	for _, c := range creds {
		exclude = append(exclude, c.Descriptor())
	}
	opts := append(passkeyRegistrationOptions(), webauthn.WithExclusions(exclude))
	options, session, err := wa.BeginRegistration(wu, opts...)
	if err != nil {
		return "", nil, err
	}
	cid, err := store.Put(ceremonyEntry{
		kind:        "register",
		session:     *session,
		userID:      user.ID,
		username:    user.Username,
		displayName: user.DisplayName,
	})
	if err != nil {
		return "", nil, err
	}
	return cid, options, nil
}

func (s *Service) FinishAddPasskey(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, user *User, challengeID, passkeyName string, rawCred json.RawMessage) (*PasskeyInfo, error) {
	entry, ok := store.Take(challengeID, "register")
	if !ok || entry.userID != user.ID {
		return nil, ErrInvalidChallenge
	}
	creds, err := s.loadUserCredentials(ctx, user.ID)
	if err != nil {
		return nil, err
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(rawCred))
	if err != nil {
		return nil, fmt.Errorf("invalid passkey response: %w", err)
	}
	wu := &webAuthnUser{id: user.ID, username: user.Username, displayName: user.DisplayName, creds: creds}
	cred, err := wa.CreateCredential(wu, entry.session, parsed)
	if err != nil {
		return nil, fmt.Errorf("verify passkey: %w", err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return nil, err
	}
	passkeyName = strings.TrimSpace(passkeyName)
	if passkeyName == "" {
		passkeyName = "Passkey"
	}
	if len(passkeyName) > 80 {
		passkeyName = passkeyName[:80]
	}
	var created time.Time
	if err := s.db.QueryRow(ctx,
		`INSERT INTO webauthn_credentials (id, user_id, name, credential_json) VALUES ($1, $2, $3, $4) RETURNING created_at`,
		cred.ID, user.ID, passkeyName, credJSON,
	).Scan(&created); err != nil {
		return nil, err
	}
	return &PasskeyInfo{
		ID:        base64.RawURLEncoding.EncodeToString(cred.ID),
		Name:      passkeyName,
		CreatedAt: created,
	}, nil
}

func (s *Service) DeletePasskey(ctx context.Context, userID, encodedID string) error {
	rawID, err := base64.RawURLEncoding.DecodeString(encodedID)
	if err != nil || len(rawID) == 0 {
		return ErrPasskeyNotFound
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var hasPassword bool
		if err := tx.QueryRow(ctx, `SELECT password_hash <> '' FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&hasPassword); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = $1`, userID).Scan(&total); err != nil {
			return err
		}
		if !hasPassword && total <= 1 {
			return ErrLockoutPrevented
		}
		tag, err := tx.Exec(ctx, `DELETE FROM webauthn_credentials WHERE id = $1 AND user_id = $2`, rawID, userID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrPasskeyNotFound
		}
		return nil
	})
}

func (s *Service) SetPassword(ctx context.Context, userID, currentPassword, newPassword string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var existingHash string
		if err := tx.QueryRow(ctx, `SELECT password_hash FROM users WHERE id = $1 FOR UPDATE`, userID).Scan(&existingHash); err != nil {
			return err
		}
		if existingHash != "" && !VerifyPassword(currentPassword, existingHash) {
			return ErrCredentials
		}
		if newPassword == "" {
			var passkeyCount int
			if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM webauthn_credentials WHERE user_id = $1`, userID).Scan(&passkeyCount); err != nil {
				return err
			}
			if passkeyCount == 0 {
				return ErrLockoutPrevented
			}
			_, err := tx.Exec(ctx, `UPDATE users SET password_hash = '' WHERE id = $1`, userID)
			return err
		}
		if len(newPassword) < 8 {
			return ErrInvalidUser
		}
		hash, err := HashPassword(newPassword)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE users SET password_hash = $1 WHERE id = $2`, hash, userID)
		return err
	})
}

// --- Household user management ---

func (s *Service) ListUsers(ctx context.Context) ([]UserSummary, error) {
	rows, err := s.db.Query(ctx, `
		SELECT u.id, u.username, u.display_name, u.role, (u.password_hash <> ''),
		       COUNT(c.id), u.created_at
		FROM users u
		LEFT JOIN webauthn_credentials c ON c.user_id = u.id
		GROUP BY u.id
		ORDER BY u.created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]UserSummary, 0)
	for rows.Next() {
		var u UserSummary
		if err := rows.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.HasPassword, &u.PasskeyCount, &u.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Service) DeleteUser(ctx context.Context, actorID, targetID string) error {
	if actorID == targetID {
		return ErrLockoutPrevented
	}
	tag, err := s.db.Exec(ctx, `DELETE FROM users WHERE id = $1`, targetID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrUserNotFound
	}
	return nil
}

func IsUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// --- CLI Recovery & Passkey Reset ---

func (s *Service) CreateRecoveryToken(ctx context.Context, username string) (string, *User, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	var u User
	err := s.db.QueryRow(ctx,
		`SELECT id, username, display_name, role, created_at FROM users WHERE username = $1`,
		username,
	).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, ErrUserNotFound
	}
	if err != nil {
		return "", nil, err
	}
	rawTok, err := generateToken()
	if err != nil {
		return "", nil, err
	}
	_, _ = s.db.Exec(ctx, `DELETE FROM recovery_tokens WHERE expires_at <= NOW()`)
	if _, err := s.db.Exec(ctx,
		`INSERT INTO recovery_tokens (token_hash, user_id, expires_at) VALUES ($1, $2, NOW() + INTERVAL '15 minutes')`,
		hashToken(rawTok), u.ID,
	); err != nil {
		return "", nil, err
	}
	return rawTok, &u, nil
}

func (s *Service) BeginPasskeyRecovery(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, rawToken string) (string, *User, *protocol.CredentialCreation, error) {
	var u User
	err := s.db.QueryRow(ctx, `
		SELECT u.id, u.username, u.display_name, u.role, u.created_at
		FROM recovery_tokens r
		JOIN users u ON u.id = r.user_id
		WHERE r.token_hash = $1 AND r.expires_at > NOW()
	`, hashToken(rawToken)).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil, ErrInvalidRecovery
	}
	if err != nil {
		return "", nil, nil, err
	}
	wu := &webAuthnUser{id: u.ID, username: u.Username, displayName: u.DisplayName}
	options, session, err := wa.BeginRegistration(wu, passkeyRegistrationOptions()...)
	if err != nil {
		return "", nil, nil, err
	}
	cid, err := store.Put(ceremonyEntry{
		kind:        "recovery",
		session:     *session,
		userID:      u.ID,
		username:    u.Username,
		displayName: u.DisplayName,
	})
	if err != nil {
		return "", nil, nil, err
	}
	return cid, &u, options, nil
}

func (s *Service) FinishPasskeyRecovery(ctx context.Context, wa *webauthn.WebAuthn, store *ChallengeStore, rawToken, challengeID, passkeyName string, clearExisting bool, rawCred json.RawMessage) (string, *User, error) {
	entry, ok := store.Take(challengeID, "recovery")
	if !ok {
		return "", nil, ErrInvalidChallenge
	}
	parsed, err := protocol.ParseCredentialCreationResponseBody(bytes.NewReader(rawCred))
	if err != nil {
		return "", nil, fmt.Errorf("invalid passkey response: %w", err)
	}
	wu := &webAuthnUser{id: entry.userID, username: entry.username, displayName: entry.displayName}
	cred, err := wa.CreateCredential(wu, entry.session, parsed)
	if err != nil {
		return "", nil, fmt.Errorf("verify passkey: %w", err)
	}
	credJSON, err := json.Marshal(cred)
	if err != nil {
		return "", nil, err
	}
	passkeyName = strings.TrimSpace(passkeyName)
	if passkeyName == "" {
		passkeyName = "Recovered Passkey"
	}
	if len(passkeyName) > 80 {
		passkeyName = passkeyName[:80]
	}

	var user User
	var sessionTok string
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var uid string
		err := tx.QueryRow(ctx,
			`DELETE FROM recovery_tokens WHERE token_hash = $1 AND expires_at > NOW() RETURNING user_id`,
			hashToken(rawToken),
		).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) || uid != entry.userID {
			return ErrInvalidRecovery
		}
		if err != nil {
			return err
		}
		if clearExisting {
			if _, err := tx.Exec(ctx, `DELETE FROM webauthn_credentials WHERE user_id = $1`, uid); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, uid); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx,
			`INSERT INTO webauthn_credentials (id, user_id, name, credential_json) VALUES ($1, $2, $3, $4)`,
			cred.ID, uid, passkeyName, credJSON,
		); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx,
			`SELECT id, username, display_name, role, created_at FROM users WHERE id = $1`,
			uid,
		).Scan(&user.ID, &user.Username, &user.DisplayName, &user.Role, &user.CreatedAt); err != nil {
			return err
		}
		sessionTok, err = createSession(ctx, tx, uid, "recovery-passkey")
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return sessionTok, &user, nil
}

func (s *Service) ResetPasswordByUsername(ctx context.Context, username, newPassword string) (string, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	if newPassword == "" {
		// Generate a clean 20-char random password for emergency recovery.
		b := make([]byte, 15)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		newPassword = base64.RawURLEncoding.EncodeToString(b)
	}
	if len(newPassword) < 8 {
		return "", ErrInvalidUser
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return "", err
	}
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var uid string
		err := tx.QueryRow(ctx, `UPDATE users SET password_hash = $1 WHERE username = $2 RETURNING id`, hash, username).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, uid)
		return err
	})
	if err != nil {
		return "", err
	}
	return newPassword, nil
}

func (s *Service) ClearPasskeysByUsername(ctx context.Context, username string) (int64, error) {
	username = strings.TrimSpace(strings.ToLower(username))
	var removed int64
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var uid string
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE username = $1`, username).Scan(&uid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUserNotFound
		}
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM webauthn_credentials WHERE user_id = $1`, uid)
		if err != nil {
			return err
		}
		removed = tag.RowsAffected()
		_, err = tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, uid)
		return err
	})
	return removed, err
}
