package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type providerDTO struct {
	ID              string    `json:"id"`
	Name            string    `json:"name"`
	IMAPHost        string    `json:"imap_host"`
	IMAPPort        int       `json:"imap_port"`
	SMTPHost        string    `json:"smtp_host"`
	SMTPPort        int       `json:"smtp_port"`
	DefaultSyncMode string    `json:"default_sync_mode"`
	UsernameMode    string    `json:"username_mode"`
	AuthHint        string    `json:"auth_hint"`
	Builtin         bool      `json:"builtin"`
	AccountCount    int       `json:"account_count"`
	CreatedAt       time.Time `json:"created_at"`
}

type providerInput struct {
	Name            string `json:"name"`
	IMAPHost        string `json:"imap_host"`
	IMAPPort        int    `json:"imap_port"`
	SMTPHost        string `json:"smtp_host"`
	SMTPPort        int    `json:"smtp_port"`
	DefaultSyncMode string `json:"default_sync_mode"`
	UsernameMode    string `json:"username_mode"`
	AuthHint        string `json:"auth_hint"`
}

func validSyncMode(m string) bool {
	switch m {
	case "two_way", "two_way_keep_archive", "pull_only", "pull_and_delete":
		return true
	default:
		return false
	}
}

func validUsernameMode(m string) bool {
	switch m {
	case "email", "local_part", "manual":
		return true
	default:
		return false
	}
}

func validMailHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	if strings.ContainsAny(h, " \t\r\n/:@") {
		return false
	}
	return true
}

func normalizeProviderInput(in *providerInput) string {
	in.Name = strings.TrimSpace(in.Name)
	in.IMAPHost = strings.TrimSpace(in.IMAPHost)
	in.SMTPHost = strings.TrimSpace(in.SMTPHost)
	in.AuthHint = strings.TrimSpace(in.AuthHint)
	in.DefaultSyncMode = strings.TrimSpace(in.DefaultSyncMode)
	in.UsernameMode = strings.TrimSpace(in.UsernameMode)

	if in.IMAPPort == 0 {
		in.IMAPPort = 993
	}
	if in.SMTPPort == 0 {
		in.SMTPPort = 465
	}
	if in.DefaultSyncMode == "" {
		in.DefaultSyncMode = "two_way"
	}
	if in.UsernameMode == "" {
		in.UsernameMode = "email"
	}

	if in.Name == "" || len(in.Name) > 80 || strings.ContainsAny(in.Name, "\r\n") {
		return "provider name is required (max 80 chars)"
	}
	if !validMailHost(in.IMAPHost) || !validMailHost(in.SMTPHost) {
		return "valid imap_host and smtp_host hostnames are required"
	}
	if in.IMAPPort != 993 || (in.SMTPPort != 465 && in.SMTPPort != 587) {
		return "imap_port must be 993 and smtp_port must be 465 or 587"
	}
	if !validSyncMode(in.DefaultSyncMode) {
		return "invalid default_sync_mode"
	}
	if !validUsernameMode(in.UsernameMode) {
		return "invalid username_mode"
	}
	if len(in.AuthHint) > 240 || strings.ContainsAny(in.AuthHint, "\r\n") {
		return "auth_hint must be single-line and at most 240 chars"
	}
	return ""
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT p.id, p.name, p.imap_host, p.imap_port, p.smtp_host, p.smtp_port,
		       p.default_sync_mode, p.username_mode, p.auth_hint, p.builtin, p.created_at,
		       COALESCE((SELECT COUNT(*) FROM mail_accounts a WHERE a.provider_id = p.id), 0)
		FROM mail_providers p
		ORDER BY p.builtin DESC, lower(p.name) ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()
	out := make([]providerDTO, 0)
	for rows.Next() {
		var p providerDTO
		if err := rows.Scan(&p.ID, &p.Name, &p.IMAPHost, &p.IMAPPort, &p.SMTPHost, &p.SMTPPort,
			&p.DefaultSyncMode, &p.UsernameMode, &p.AuthHint, &p.Builtin, &p.CreatedAt, &p.AccountCount); err == nil {
			out = append(out, p)
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"providers": out})
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in providerInput
	if err := sdk.DecodeJSON(w, r, 1<<20, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if msg := normalizeProviderInput(&in); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	id := uuid.NewString()
	var created time.Time
	err := s.db.QueryRow(r.Context(), `
		INSERT INTO mail_providers (
			id, name, imap_host, imap_port, smtp_host, smtp_port,
			default_sync_mode, username_mode, auth_hint, builtin
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,FALSE)
		RETURNING created_at
	`, id, in.Name, in.IMAPHost, in.IMAPPort, in.SMTPHost, in.SMTPPort,
		in.DefaultSyncMode, in.UsernameMode, in.AuthHint).Scan(&created)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeErr(w, http.StatusConflict, "a provider with this name already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusCreated, providerDTO{
		ID:              id,
		Name:            in.Name,
		IMAPHost:        in.IMAPHost,
		IMAPPort:        in.IMAPPort,
		SMTPHost:        in.SMTPHost,
		SMTPPort:        in.SMTPPort,
		DefaultSyncMode: in.DefaultSyncMode,
		UsernameMode:    in.UsernameMode,
		AuthHint:        in.AuthHint,
		Builtin:         false,
		AccountCount:    0,
		CreatedAt:       created,
	})
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "provider id required")
		return
	}
	var in providerInput
	if err := sdk.DecodeJSON(w, r, 1<<20, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	var updated providerDTO
	err := pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		var existing providerDTO
		err := tx.QueryRow(r.Context(), `
			SELECT id, name, imap_host, imap_port, smtp_host, smtp_port,
			       default_sync_mode, username_mode, auth_hint, builtin, created_at
			FROM mail_providers WHERE id = $1 FOR UPDATE
		`, id).Scan(&existing.ID, &existing.Name, &existing.IMAPHost, &existing.IMAPPort,
			&existing.SMTPHost, &existing.SMTPPort, &existing.DefaultSyncMode,
			&existing.UsernameMode, &existing.AuthHint, &existing.Builtin, &existing.CreatedAt)
		if err != nil {
			return err
		}
		if existing.Builtin {
			// Keep built-in server hostnames/ports immutable while allowing default sync/hint preferences.
			in.Name = existing.Name
			in.IMAPHost = existing.IMAPHost
			in.IMAPPort = existing.IMAPPort
			in.SMTPHost = existing.SMTPHost
			in.SMTPPort = existing.SMTPPort
		}
		if msg := normalizeProviderInput(&in); msg != "" {
			return errValidation(msg)
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE mail_providers
			SET name=$2, imap_host=$3, imap_port=$4, smtp_host=$5, smtp_port=$6,
			    default_sync_mode=$7, username_mode=$8, auth_hint=$9
			WHERE id=$1
		`, id, in.Name, in.IMAPHost, in.IMAPPort, in.SMTPHost, in.SMTPPort,
			in.DefaultSyncMode, in.UsernameMode, in.AuthHint); err != nil {
			return err
		}
		providerLabel := in.Name
		if existing.ID == "gmail" {
			providerLabel = "gmail"
		}
		if _, err := tx.Exec(r.Context(), `
			UPDATE mail_accounts
			SET provider=$2, imap_host=$3, imap_port=$4, smtp_host=$5, smtp_port=$6, sync_mode=$7
			WHERE provider_id=$1
		`, id, providerLabel, in.IMAPHost, in.IMAPPort, in.SMTPHost, in.SMTPPort, in.DefaultSyncMode); err != nil {
			return err
		}
		var count int
		_ = tx.QueryRow(r.Context(), `SELECT COUNT(*) FROM mail_accounts WHERE provider_id = $1`, id).Scan(&count)
		updated = providerDTO{
			ID:              existing.ID,
			Name:            in.Name,
			IMAPHost:        in.IMAPHost,
			IMAPPort:        in.IMAPPort,
			SMTPHost:        in.SMTPHost,
			SMTPPort:        in.SMTPPort,
			DefaultSyncMode: in.DefaultSyncMode,
			UsernameMode:    in.UsernameMode,
			AuthHint:        in.AuthHint,
			Builtin:         existing.Builtin,
			AccountCount:    count,
			CreatedAt:       existing.CreatedAt,
		}
		return nil
	})
	if err != nil {
		var ve errValidation
		if errors.As(err, &ve) {
			writeErr(w, http.StatusBadRequest, string(ve))
			return
		}
		if errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, http.StatusNotFound, "provider not found")
			return
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			writeErr(w, http.StatusConflict, "a provider with this name already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	if s.workers != nil {
		_ = s.workers.Reconcile(r.Context())
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, "provider id required")
		return
	}
	var builtin bool
	err := s.db.QueryRow(r.Context(), `SELECT builtin FROM mail_providers WHERE id = $1`, id).Scan(&builtin)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "provider not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	if builtin {
		writeErr(w, http.StatusBadRequest, "built-in provider cannot be deleted")
		return
	}
	if _, err := s.db.Exec(r.Context(), `DELETE FROM mail_providers WHERE id = $1`, id); err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

type errValidation string

func (e errValidation) Error() string { return string(e) }
