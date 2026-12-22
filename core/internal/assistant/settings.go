package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

const scope = "core.assistant"

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/-]{0,159}$`)
var ErrInvalid = errors.New("invalid assistant request")
var ErrForbidden = errors.New("assistant permission denied")
var ErrConflict = errors.New("assistant conversation busy or consent no longer valid")

type Settings struct {
	Provider        string          `json:"provider"`
	Model           string          `json:"model"`
	BaseURL         string          `json:"base_url"`
	RequireApproval bool            `json:"require_approval_for_metadata"`
	Configured      map[string]bool `json:"configured,omitempty"`
}

type SettingsUpdate struct {
	Provider        *string            `json:"provider"`
	Model           *string            `json:"model"`
	BaseURL         *string            `json:"base_url"`
	RequireApproval *bool              `json:"require_approval_for_metadata"`
	Keys            map[string]*string `json:"api_keys"` // null or empty explicitly clears a key
}

func validProvider(name string) bool {
	switch name {
	case "gemini", "claude", "openai", "openai_compat":
		return true
	}
	return false
}

func validModel(provider, model string) bool {
	if !modelName.MatchString(model) || strings.Contains(model, "..") {
		return false
	}
	return validProvider(provider) && (provider != "gemini" || !strings.ContainsAny(model, "/:"))
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery && (u.Scheme == "https" || u.Scheme == "http")
}

type queryer interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readSettings(ctx context.Context, q queryer, provider string) (Settings, string, error) {
	cfg := Settings{Provider: "gemini", Model: "gemini-2.5-flash"}
	var raw, encrypted string
	var names []string
	err := q.QueryRow(ctx, `SELECT COALESCE((SELECT value FROM core_settings WHERE key=$1),'{}'),
 ARRAY(SELECT name FROM secrets WHERE scope=$1),
 COALESCE((SELECT ciphertext FROM secrets WHERE scope=$1 AND name=$2),'')`, scope, provider+"_api_key").Scan(&raw, &names, &encrypted)
	if err != nil {
		return cfg, "", err
	}
	if err = json.Unmarshal([]byte(raw), &cfg); err != nil {
		return cfg, "", err
	}
	cfg.Configured = map[string]bool{}
	for _, name := range names {
		cfg.Configured[strings.TrimSuffix(name, "_api_key")] = true
	}
	return cfg, encrypted, nil
}

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	cfg, _, err := readSettings(ctx, s.db, "")
	return cfg, err
}

func (s *Service) UpdateSettings(ctx context.Context, in SettingsUpdate) (Settings, error) {
	var cfg Settings
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtext($1))", scope); err != nil {
			return err
		}
		current, _, err := readSettings(ctx, tx, "")
		if err != nil {
			return err
		}
		cfg = current
		if in.Provider != nil {
			cfg.Provider = *in.Provider
		}
		if in.Model != nil {
			cfg.Model = strings.TrimSpace(*in.Model)
		}
		if in.RequireApproval != nil {
			cfg.RequireApproval = *in.RequireApproval
		}
		if in.BaseURL != nil {
			cfg.BaseURL = strings.TrimRight(strings.TrimSpace(*in.BaseURL), "/")
			if cfg.BaseURL != "" && !validURL(cfg.BaseURL) {
				return ErrInvalid
			}
			if cfg.BaseURL != current.BaseURL {
				if in.Keys == nil {
					in.Keys = map[string]*string{}
				}
				if _, ok := in.Keys["openai_compat"]; !ok {
					in.Keys["openai_compat"] = nil
				}
			}
		}
		if !validModel(cfg.Provider, cfg.Model) || cfg.Provider == "openai_compat" && cfg.BaseURL == "" {
			return ErrInvalid
		}
		for provider, key := range in.Keys {
			if !validProvider(provider) {
				return ErrInvalid
			}
			name := provider + "_api_key"
			if key == nil || *key == "" {
				_, err = tx.Exec(ctx, "DELETE FROM secrets WHERE scope=$1 AND name=$2", scope, name)
			} else {
				if s.vault == nil || len(*key) > 4096 || strings.ContainsAny(*key, " \t\r\n") {
					return ErrInvalid
				}
				ciphertext, e := s.vault.Encrypt([]byte(*key))
				if e != nil {
					return e
				}
				_, err = tx.Exec(ctx, `INSERT INTO secrets(scope,name,ciphertext) VALUES($1,$2,$3)
 ON CONFLICT(scope,name) DO UPDATE SET ciphertext=excluded.ciphertext,updated_at=now()`, scope, name, ciphertext)
			}
			if err != nil {
				return err
			}
		}
		cfg.Configured = nil
		data, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO core_settings(key,value) VALUES($1,$2)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=now()`, scope, string(data))
		return err
	})
	if err != nil {
		return Settings{}, err
	}
	return s.Settings(ctx)
}

func (s *Service) provider(ctx context.Context, c Conversation) (Provider, Settings, error) {
	cfg, encrypted, err := readSettings(ctx, s.db, c.Provider)
	if err != nil {
		return nil, cfg, err
	}
	if !validModel(c.Provider, c.Model) {
		return nil, cfg, ErrInvalid
	}
	r := remote{client: &http.Client{Timeout: 90 * time.Second, CheckRedirect: noRedirect}}
	if encrypted != "" {
		if s.vault == nil {
			return nil, cfg, ErrProvider
		}
		key, err := s.vault.Decrypt(encrypted)
		if err != nil {
			return nil, cfg, ErrProvider
		}
		r.key = string(key)
	} else if c.Provider != "openai_compat" {
		return nil, cfg, ErrProvider
	}
	switch c.Provider {
	case "gemini":
		r.endpoint = "https://generativelanguage.googleapis.com/v1beta/models/" + c.Model + ":generateContent"
		return gemini{r}, cfg, nil
	case "claude":
		r.endpoint = "https://api.anthropic.com/v1/messages"
		return claude{r, c.Model}, cfg, nil
	case "openai":
		r.endpoint = "https://api.openai.com/v1/chat/completions"
	case "openai_compat":
		if c.ProviderURL != cfg.BaseURL || !validURL(cfg.BaseURL) {
			return nil, cfg, ErrConflict
		}
		base := cfg.BaseURL
		if !strings.HasSuffix(base, "/v1") {
			base += "/v1"
		}
		r.endpoint = base + "/chat/completions"
	}
	return openAI{r, c.Model}, cfg, nil
}
