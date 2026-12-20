package api

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/google/uuid"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

var validColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

type accountInput struct {
	Label        string `json:"label"`
	AccountGroup string `json:"account_group"`
	EmailAddress string `json:"email_address"`
	Color        string `json:"color"`
	Provider     string `json:"provider"`
	ProviderID   string `json:"provider_id"`
	IMAPHost     string `json:"imap_host"`
	IMAPPort     int    `json:"imap_port"`
	SMTPHost     string `json:"smtp_host"`
	SMTPPort     int    `json:"smtp_port"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	SyncMode     string `json:"sync_mode"`
}

func nullProvider(id string) *string {
	if id == "" {
		return nil
	}
	return &id
}

func (req *accountInput) normalize(ctx context.Context, db interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}) error {
	req.EmailAddress = strings.TrimSpace(req.EmailAddress)
	req.ProviderID = strings.TrimSpace(req.ProviderID)
	req.Username = strings.TrimSpace(req.Username)
	req.Label = strings.TrimSpace(req.Label)
	req.AccountGroup = strings.TrimSpace(req.AccountGroup)
	req.IMAPHost = strings.TrimSpace(req.IMAPHost)
	req.SMTPHost = strings.TrimSpace(req.SMTPHost)
	sender, err := mail.ParseAddress(req.EmailAddress)
	if err != nil || sender.Address != req.EmailAddress || strings.ContainsAny(req.Label, "\r\n") || strings.ContainsAny(req.AccountGroup, "\r\n") || len(req.AccountGroup) > 80 {
		return errValidation("invalid account address, name or group")
	}

	usernameMode := "email"

	if req.ProviderID != "" {
		var p providerDTO
		err := db.QueryRow(ctx, `
			SELECT id, name, imap_host, imap_port, smtp_host, smtp_port, default_sync_mode, username_mode
			FROM mail_providers WHERE id = $1
		`, req.ProviderID).Scan(&p.ID, &p.Name, &p.IMAPHost, &p.IMAPPort, &p.SMTPHost, &p.SMTPPort, &p.DefaultSyncMode, &p.UsernameMode)
		if errors.Is(err, pgx.ErrNoRows) {
			return errValidation("selected mail provider not found")
		}
		if err != nil {
			return err
		}

		usernameMode = p.UsernameMode
		if p.ID == "gmail" {
			req.Provider = "gmail"
		} else {
			req.Provider = p.Name
		}
		req.IMAPHost = p.IMAPHost
		req.IMAPPort = p.IMAPPort
		req.SMTPHost = p.SMTPHost
		req.SMTPPort = p.SMTPPort
		if req.SyncMode == "" {
			req.SyncMode = p.DefaultSyncMode
		}
	}

	if !validMailHost(req.IMAPHost) || !validMailHost(req.SMTPHost) {
		return errValidation("select a mail provider or supply valid imap_host and smtp_host")
	}
	if req.IMAPPort == 0 {
		req.IMAPPort = 993
	}
	if req.SMTPPort == 0 {
		req.SMTPPort = 465
	}
	if req.IMAPPort != 993 || (req.SMTPPort != 465 && req.SMTPPort != 587) {
		return errValidation("invalid IMAP or SMTP port")
	}
	if req.Username == "" {
		switch usernameMode {
		case "local_part":
			if local, _, ok := strings.Cut(req.EmailAddress, "@"); ok && local != "" {
				req.Username = local
			} else {
				req.Username = req.EmailAddress
			}
		case "manual":
			return errValidation("username is required for this provider")
		default:
			req.Username = req.EmailAddress
		}
	}
	if req.Label == "" {
		req.Label = req.EmailAddress
	}
	if req.Color == "" {
		req.Color = "#3b82f6"
	}
	if req.SyncMode == "" {
		req.SyncMode = "two_way"
	}
	if !validColor.MatchString(req.Color) {
		return errValidation("invalid badge color")
	}
	if !validSyncMode(req.SyncMode) {
		return errValidation("invalid sync_mode")
	}
	if req.Provider == "" {
		req.Provider = "custom"
	}

	return nil
}

func accountError(w http.ResponseWriter, err error) {
	var validation errValidation
	switch {
	case errors.As(err, &validation):
		writeErr(w, 400, string(validation))
	case errors.Is(err, pgx.ErrNoRows):
		writeErr(w, 404, "account not found")
	default:
		writeErr(w, 500, "mail unavailable")
	}
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var req accountInput
	if err := sdk.DecodeJSON(w, r, 1<<20, &req); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if req.Password == "" {
		writeErr(w, 400, "password is required")
		return
	}
	if req.ProviderID == "" && req.Provider == "gmail" {
		req.ProviderID = "gmail"
	}
	if err := req.normalize(r.Context(), s.db); err != nil {
		accountError(w, err)
		return
	}
	enc, err := s.box.Encrypt(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	id := uuid.NewString()
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO mail_accounts (
			id, label, account_group, email_address, color, provider, provider_id,
			imap_host, imap_port, smtp_host, smtp_port,
			username, password_enc, sync_mode, enabled
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,TRUE)
	`, id, req.Label, req.AccountGroup, req.EmailAddress, req.Color, req.Provider, nullProvider(req.ProviderID),
		req.IMAPHost, req.IMAPPort, req.SMTPHost, req.SMTPPort,
		req.Username, enc, req.SyncMode)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	if s.workers != nil {
		_ = s.workers.Reconcile(r.Context())
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "email_address": req.EmailAddress, "provider": req.Provider, "provider_id": req.ProviderID})
}

func (s *Server) handleUpdateAccount(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Label        *string `json:"label"`
		AccountGroup *string `json:"account_group"`
		Color        *string `json:"color"`
		ProviderID   *string `json:"provider_id"`
		SyncMode     *string `json:"sync_mode"`
		Username     *string `json:"username"`
		Password     string  `json:"password"`
	}
	if err := sdk.DecodeJSON(w, r, 1<<20, &in); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	id, ctx := r.PathValue("id"), r.Context()
	var req accountInput
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var enc string
		// Match the provider editor's lock order when changing templates.
		if in.ProviderID != nil && *in.ProviderID != "" {
			if _, err := tx.Exec(ctx, "SELECT id FROM mail_providers WHERE id=$1 FOR SHARE", *in.ProviderID); err != nil {
				return err
			}
		}
		err := tx.QueryRow(ctx, `SELECT label,account_group,email_address,color,provider,coalesce(provider_id,''),imap_host,imap_port,smtp_host,smtp_port,username,password_enc,sync_mode
 FROM mail_accounts WHERE id=$1 FOR UPDATE`, id).Scan(&req.Label, &req.AccountGroup, &req.EmailAddress, &req.Color, &req.Provider, &req.ProviderID, &req.IMAPHost, &req.IMAPPort, &req.SMTPHost, &req.SMTPPort, &req.Username, &enc, &req.SyncMode)
		if err != nil {
			return err
		}
		if in.Label != nil {
			req.Label = *in.Label
		}
		if in.AccountGroup != nil {
			req.AccountGroup = *in.AccountGroup
		}
		if in.Color != nil {
			req.Color = *in.Color
		}
		if in.ProviderID != nil && *in.ProviderID != req.ProviderID {
			if strings.TrimSpace(*in.ProviderID) == "" {
				return errValidation("select a mail provider")
			}
			req.ProviderID = *in.ProviderID
			req.Username = ""
			req.SyncMode = ""
		}
		if in.Username != nil {
			req.Username = *in.Username
		}
		if in.SyncMode != nil {
			req.SyncMode = *in.SyncMode
		}
		if err := req.normalize(ctx, tx); err != nil {
			return err
		}
		if in.Password != "" {
			enc, err = s.box.Encrypt(in.Password)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `UPDATE mail_accounts SET label=$2,account_group=$3,color=$4,provider=$5,provider_id=$6,
 imap_host=$7,imap_port=$8,smtp_host=$9,smtp_port=$10,username=$11,password_enc=$12,sync_mode=$13
 WHERE id=$1`, id, req.Label, req.AccountGroup, req.Color, req.Provider, nullProvider(req.ProviderID), req.IMAPHost, req.IMAPPort, req.SMTPHost, req.SMTPPort, req.Username, enc, req.SyncMode)
		return err
	})
	if err != nil {
		accountError(w, err)
		return
	}
	if s.workers != nil {
		if err := s.workers.Reconcile(ctx); err != nil {
			writeErr(w, 500, "account saved, worker refresh failed")
			return
		}
	}
	writeJSON(w, 200, map[string]string{"id": id})
}

func (s *Server) handleSyncAll(w http.ResponseWriter, r *http.Request) {
	if s.workers == nil || s.workers.Reconcile(r.Context()) != nil {
		writeErr(w, 503, "sync unavailable")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]int{"syncing": s.workers.TriggerAll()})
}
