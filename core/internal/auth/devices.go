package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
)

var (
	ErrInvalidPairing  = errors.New("pairing code is invalid or has expired")
	ErrSessionNotFound = errors.New("session not found")
)

const (
	// PairingTTL is how long a pairing code can be exchanged for a session.
	PairingTTL = 5 * time.Minute
	// pairingAlphabet has 32 symbols, so one random byte maps to one symbol
	// without bias. It omits 0/O and 1/I, which are easy to confuse when a
	// code is read aloud or typed from another screen.
	pairingAlphabet   = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	pairingCodeLength = 8
	// maxActivePairingCodes bounds how many unexpired codes one user can hold,
	// so repeated requests cannot widen the guessing surface.
	maxActivePairingCodes = 5
	maxDeviceNameRunes    = 80
)

// NormalizePairingCode strips separators and case, so "abcd-efgh", "ABCD EFGH"
// and "ABCDEFGH" all name the same code. It reports false for anything that
// cannot be a code, which lets callers reject it without touching the database.
func NormalizePairingCode(raw string) (string, bool) {
	var b strings.Builder
	for _, r := range raw {
		if r == '-' || unicode.IsSpace(r) {
			continue
		}
		if b.Len() == pairingCodeLength {
			return "", false
		}
		r = unicode.ToUpper(r)
		if r > unicode.MaxASCII || !strings.ContainsRune(pairingAlphabet, r) {
			return "", false
		}
		b.WriteRune(r)
	}
	if b.Len() != pairingCodeLength {
		return "", false
	}
	return b.String(), true
}

// FormatPairingCode renders a normalized code the way people read it: XXXX-XXXX.
func FormatPairingCode(code string) string {
	half := pairingCodeLength / 2
	if len(code) != pairingCodeLength {
		return code
	}
	return code[:half] + "-" + code[half:]
}

func generatePairingCode() (string, error) {
	buf := make([]byte, pairingCodeLength)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	for i, b := range buf {
		buf[i] = pairingAlphabet[int(b)%len(pairingAlphabet)]
	}
	return string(buf), nil
}

// cleanDeviceName keeps a client-supplied device label safe to store and show:
// no control characters, collapsed whitespace, bounded length.
func cleanDeviceName(name string) string {
	fields := strings.FieldsFunc(name, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r == unicode.ReplacementChar
	})
	runes := []rune(strings.Join(fields, " "))
	if len(runes) > maxDeviceNameRunes {
		runes = runes[:maxDeviceNameRunes]
	}
	return strings.TrimSpace(string(runes))
}

// CreatePairingCode issues a single-use code that signs one more device in as
// userID. Only its SHA-256 hash is stored. The formatted code is returned once.
func (s *Service) CreatePairingCode(ctx context.Context, userID string) (string, time.Time, error) {
	code, err := generatePairingCode()
	if err != nil {
		return "", time.Time{}, err
	}
	var expiresAt time.Time
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM pairing_codes WHERE expires_at <= NOW()`); err != nil {
			return err
		}
		// Keep the newest codes only; this request adds one more.
		if _, err := tx.Exec(ctx, `
			DELETE FROM pairing_codes WHERE user_id = $1 AND code_hash NOT IN (
				SELECT code_hash FROM pairing_codes WHERE user_id = $1
				ORDER BY created_at DESC, code_hash LIMIT $2
			)`, userID, maxActivePairingCodes-1); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
			INSERT INTO pairing_codes (code_hash, user_id, expires_at)
			VALUES ($1, $2, NOW() + make_interval(secs => $3))
			RETURNING expires_at`,
			hashToken(code), userID, PairingTTL.Seconds(),
		).Scan(&expiresAt)
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return FormatPairingCode(code), expiresAt, nil
}

// ExchangePairingCode consumes a pairing code and opens a session for its
// owner. The code is deleted in the same statement that checks it, so it can
// be used at most once even when two devices race for it.
func (s *Service) ExchangePairingCode(ctx context.Context, rawCode, deviceName string) (string, *User, error) {
	code, ok := NormalizePairingCode(rawCode)
	if !ok {
		return "", nil, ErrInvalidPairing
	}
	deviceName = cleanDeviceName(deviceName)
	if deviceName == "" {
		deviceName = "Paired device"
	}
	var (
		u     User
		token string
	)
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var userID string
		err := tx.QueryRow(ctx,
			`DELETE FROM pairing_codes WHERE code_hash = $1 AND expires_at > NOW() RETURNING user_id`,
			hashToken(code),
		).Scan(&userID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidPairing
		}
		if err != nil {
			return err
		}
		err = tx.QueryRow(ctx,
			`SELECT id, username, display_name, role, created_at FROM users WHERE id = $1`, userID,
		).Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidPairing
		}
		if err != nil {
			return err
		}
		token, err = createSession(ctx, tx, u.ID, deviceName)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return token, &u, nil
}

// SessionInfo describes one signed-in device. It never carries the token or its hash.
type SessionInfo struct {
	ID         string    `json:"id"`
	DeviceName string    `json:"device_name"`
	CreatedAt  time.Time `json:"created_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

// ListSessions returns the user's unexpired sessions, the calling one first.
func (s *Service) ListSessions(ctx context.Context, userID, currentToken string) ([]SessionInfo, error) {
	rows, err := s.db.Query(ctx, `
		SELECT id, device_name, created_at, expires_at, token_hash = $2 AS is_current
		FROM sessions
		WHERE user_id = $1 AND expires_at > NOW()
		ORDER BY is_current DESC, created_at DESC, id`,
		userID, hashToken(currentToken),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]SessionInfo, 0)
	for rows.Next() {
		var info SessionInfo
		if err := rows.Scan(&info.ID, &info.DeviceName, &info.CreatedAt, &info.ExpiresAt, &info.Current); err != nil {
			return nil, err
		}
		out = append(out, info)
	}
	return out, rows.Err()
}

// RevokeSession signs one of the user's devices out. A session that belongs to
// someone else is reported exactly like one that does not exist. It reports
// whether the revoked session was the one identified by currentToken.
func (s *Service) RevokeSession(ctx context.Context, userID, sessionID, currentToken string) (bool, error) {
	var tokenHash string
	err := s.db.QueryRow(ctx,
		`DELETE FROM sessions WHERE id = $1 AND user_id = $2 RETURNING token_hash`,
		sessionID, userID,
	).Scan(&tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrSessionNotFound
	}
	if err != nil {
		return false, err
	}
	return currentToken != "" && tokenHash == hashToken(currentToken), nil
}
