package sdk

import (
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
)

const KnownExampleMasterKey = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// LoadMasterKey loads and validates HOMECORE_MASTER_KEY.
// Fails fast in production when missing or set to the example key unless HOMECORE_DEV=1.
func LoadMasterKey() ([]byte, error) {
	raw := strings.TrimSpace(os.Getenv("HOMECORE_MASTER_KEY"))
	isDev := os.Getenv("HOMECORE_DEV") == "1"
	if raw == "" {
		if isDev {
			log.Println("WARN: HOMECORE_MASTER_KEY unset (HOMECORE_DEV=1); deriving deterministic local dev key")
			return DeriveSubkey([]byte("homecore-local-dev-only-key-material"), "dev-master"), nil
		}
		return nil, errors.New("HOMECORE_MASTER_KEY is required (64-char hex); set HOMECORE_DEV=1 only for local development")
	}
	if strings.EqualFold(raw, KnownExampleMasterKey) && !isDev {
		return nil, errors.New("HOMECORE_MASTER_KEY is set to the example placeholder key; generate a unique key with 'openssl rand -hex 32'")
	}
	key, err := hex.DecodeString(raw)
	if err != nil || len(key) != 32 {
		return nil, errors.New("HOMECORE_MASTER_KEY must be a 64-character hex string (32 bytes)")
	}
	return key, nil
}

// DeriveSubkey derives an independent 32-byte key for a named purpose using HKDF-SHA256 (RFC 5869).
func DeriveSubkey(masterKey []byte, purpose string) []byte {
	// HKDF-Extract with fixed domain salt
	extract := hmac.New(sha256.New, []byte("homecore-hkdf-v1"))
	extract.Write(masterKey)
	prk := extract.Sum(nil)

	// HKDF-Expand (single 32-byte block)
	expand := hmac.New(sha256.New, prk)
	expand.Write([]byte(purpose))
	expand.Write([]byte{0x01})
	return expand.Sum(nil)
}

// DeriveTokenKeyPair deterministically derives Core's Ed25519 module-token keypair from masterKey.
// Core keeps the private key; modules only ever receive the public key.
func DeriveTokenKeyPair(masterKey []byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	seed := DeriveSubkey(masterKey, "homecore-module-token-ed25519")
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	return pub, priv
}

func EncodePublicKey(pub ed25519.PublicKey) string {
	return base64.RawURLEncoding.EncodeToString(pub)
}

func DecodePublicKey(encoded string) (ed25519.PublicKey, error) {
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, fmt.Errorf("decode ed25519 pubkey: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("invalid ed25519 pubkey length %d", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}
