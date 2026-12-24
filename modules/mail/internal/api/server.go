package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/blob"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/htmlsafe"
	"github.com/homecore/homecore/modules/mail/internal/imapworker"
	"github.com/homecore/homecore/modules/mail/internal/rules"
	mailsmtp "github.com/homecore/homecore/modules/mail/internal/smtp"
	"github.com/homecore/homecore/modules/mail/internal/ui"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduleui"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	db           *pgxpool.Pool
	box          *crypto.Box
	workers      *imapworker.Manager
	blobDir      string
	submit       func(mailsmtp.AccountConfig, mailsmtp.OutgoingMessage) (string, error)
	remoteClient *http.Client
}

func NewServer(db *pgxpool.Pool, box *crypto.Box, workers *imapworker.Manager, blobDir string) *Server {
	return &Server{db: db, box: box, workers: workers, blobDir: blobDir, submit: mailsmtp.Send}
}

func (s *Server) Routes(keys *sdk.PublicKeyProvider) http.Handler {
	mux := http.NewServeMux()
	moduleui.Mount(mux, ui.Assets)
	mux.HandleFunc("GET /widget", s.widget)
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /providers", s.handleListProviders)
	mux.HandleFunc("POST /providers", s.handleCreateProvider)
	mux.HandleFunc("PUT /providers/{id}", s.handleUpdateProvider)
	mux.HandleFunc("DELETE /providers/{id}", s.handleDeleteProvider)
	mux.HandleFunc("GET /accounts", s.handleListAccounts)
	mux.HandleFunc("POST /accounts", s.handleCreateAccount)
	mux.HandleFunc("PUT /accounts/{id}", s.handleUpdateAccount)
	mux.HandleFunc("POST /sync-all", s.handleSyncAll)
	mux.HandleFunc("DELETE /accounts/{id}", s.handleDeleteAccount)
	mux.HandleFunc("POST /accounts/{id}/sync", s.handleTriggerSync)

	mux.HandleFunc("POST /assistant/preview/read_message", s.previewMessage)
	mux.HandleFunc("GET /labels", s.handleListLabels)
	mux.HandleFunc("GET /messages", s.handleListMessages)
	mux.HandleFunc("GET /messages/{id}", s.handleGetMessage)
	mux.HandleFunc("GET /messages/{id}/attachments/{attID}", s.handleAttachment)
	mux.HandleFunc("DELETE /messages/{id}", s.handleDeleteMessage)
	mux.HandleFunc("PATCH /messages/{id}", s.handlePatchMessage)
	mux.HandleFunc("POST /remote-images", s.handleRemoteImages)
	mux.HandleFunc("POST /send", s.handleSend)

	mux.HandleFunc("GET /rules", s.handleListRules)
	mux.HandleFunc("POST /rules", s.handleSaveRule)
	mux.HandleFunc("PUT /rules/{id}", s.handleSaveRule)
	mux.HandleFunc("DELETE /rules/{id}", s.handleDeleteRule)

	mux.HandleFunc("GET /search", s.handleGlobalSearch)
	return sdk.RequireModuleEd25519(keys, "core.mail", sdk.ServiceRoutes(mux, map[string]string{
		"GET /accounts": "mail:read_list", "GET /labels": "mail:read_list", "GET /messages": "mail:read_list", "GET /search": "mail:read_list",
		"GET /messages/{id}": "mail:read_body", "GET /messages/{id}/attachments/{attID}": "mail:read_attachments", "POST /send": "mail:send",
	}))
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "module": "core.mail"})
}

type accountDTO struct {
	SupportsBcc  bool       `json:"supports_bcc"`
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	AccountGroup string     `json:"account_group"`
	EmailAddress string     `json:"email_address"`
	Color        string     `json:"color"`
	Provider     string     `json:"provider"`
	ProviderID   *string    `json:"provider_id,omitempty"`
	IMAPHost     string     `json:"imap_host"`
	IMAPPort     int        `json:"imap_port"`
	SMTPHost     string     `json:"smtp_host"`
	SMTPPort     int        `json:"smtp_port"`
	Username     string     `json:"username"`
	SyncMode     string     `json:"sync_mode"`
	Enabled      bool       `json:"enabled"`
	LastSyncAt   *time.Time `json:"last_sync_at"`
	LastError    string     `json:"last_error"`
	UnreadCount  int        `json:"unread_count"`
}

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT a.id, a.label, a.account_group, a.email_address, a.color, a.provider, a.provider_id,
		       a.imap_host, a.imap_port, a.smtp_host, a.smtp_port,
		       a.username, a.sync_mode, a.enabled, a.last_sync_at, a.last_error,
		       COALESCE((SELECT COUNT(*) FROM mail_messages m WHERE m.account_id = a.id AND m.folder='INBOX' AND m.is_read = FALSE AND m.is_deleted = FALSE AND m.is_archived = FALSE AND m.is_spam = FALSE), 0)
		FROM mail_accounts a ORDER BY a.created_at ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()
	out := make([]accountDTO, 0)
	for rows.Next() {
		a := accountDTO{SupportsBcc: true}
		if err := rows.Scan(&a.ID, &a.Label, &a.AccountGroup, &a.EmailAddress, &a.Color, &a.Provider, &a.ProviderID,
			&a.IMAPHost, &a.IMAPPort, &a.SMTPHost, &a.SMTPPort,
			&a.Username, &a.SyncMode, &a.Enabled, &a.LastSyncAt, &a.LastError, &a.UnreadCount); err == nil {
			out = append(out, a)
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.db.Exec(r.Context(), `DELETE FROM mail_accounts WHERE id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	if s.workers != nil {
		_ = s.workers.Reconcile(r.Context())
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleTriggerSync(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if s.workers == nil {
		writeErr(w, http.StatusServiceUnavailable, "sync unavailable")
		return
	}
	s.workers.TriggerSync(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"syncing": id})
}

type messageSummary struct {
	Suspicious     bool      `json:"possible_prompt_injection"`
	ID             string    `json:"id"`
	AccountID      string    `json:"account_id"`
	AccountEmail   string    `json:"account_email"`
	AccountColor   string    `json:"account_color"`
	Folder         string    `json:"folder"`
	FromAddr       string    `json:"from_addr"`
	FromName       string    `json:"from_name"`
	ToAddrs        []string  `json:"to_addrs"`
	Subject        string    `json:"subject"`
	Snippet        string    `json:"snippet"`
	IsRead         bool      `json:"is_read"`
	IsStarred      bool      `json:"is_starred"`
	IsDeleted      bool      `json:"is_deleted"`
	IsArchived     bool      `json:"is_archived"`
	IsSpam         bool      `json:"is_spam"`
	LLMCategory    string    `json:"llm_category,omitempty"`
	Labels         []string  `json:"labels"`
	HasAttachments bool      `json:"has_attachments"`
	ReceivedAt     time.Time `json:"received_at"`
}

type labelSummary struct {
	Name   string `json:"name"`
	Count  int    `json:"count"`
	Unread int    `json:"unread"`
}

func (s *Server) handleListLabels(w http.ResponseWriter, r *http.Request) {
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	accountIDsRaw := strings.TrimSpace(r.URL.Query().Get("account_ids"))
	args := []any{}
	where := []string{"m.is_deleted = FALSE", "m.is_spam = FALSE"}
	argIdx := 1
	if accountID != "" {
		where = append(where, "m.account_id = $"+strconv.Itoa(argIdx))
		args = append(args, accountID)
		argIdx++
	} else if accountIDsRaw != "" {
		ids := make([]string, 0)
		for _, part := range strings.Split(accountIDsRaw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				ids = append(ids, p)
			}
		}
		if len(ids) > 0 {
			where = append(where, "m.account_id = ANY($"+strconv.Itoa(argIdx)+"::text[])")
			args = append(args, ids)
			argIdx++
		}
	}

	rows, err := s.db.Query(r.Context(), `
		SELECT lbl, COUNT(*)::int, COUNT(*) FILTER (WHERE NOT m.is_read)::int
		FROM mail_messages m, unnest(m.labels) AS lbl
		WHERE `+strings.Join(where, " AND ")+` AND lbl <> ''
		GROUP BY lbl
		ORDER BY lower(lbl) ASC
	`, args...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()
	out := make([]labelSummary, 0)
	for rows.Next() {
		var l labelSummary
		if err := rows.Scan(&l.Name, &l.Count, &l.Unread); err == nil {
			out = append(out, l)
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}

	var spamCount int
	spamWhere := []string{"m.is_deleted = FALSE", "m.is_spam = TRUE"}
	if len(where) > 2 {
		spamWhere = append(spamWhere, where[2:]...)
	}
	_ = s.db.QueryRow(r.Context(), `SELECT COUNT(*)::int FROM mail_messages m WHERE `+strings.Join(spamWhere, " AND "), args...).Scan(&spamCount)

	writeJSON(w, http.StatusOK, map[string]any{"labels": out, "spam_count": spamCount})
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	accountIDsRaw := strings.TrimSpace(r.URL.Query().Get("account_ids"))
	labelFilter := strings.TrimSpace(r.URL.Query().Get("label"))
	view := strings.TrimSpace(r.URL.Query().Get("view")) // inbox | starred | archived | sent | spam | trash | all
	limit := 50
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}

	args := []any{}
	where := []string{"m.is_deleted = FALSE"}
	argIdx := 1

	if labelFilter != "" {
		where = append(where, "m.is_spam = FALSE", "$"+strconv.Itoa(argIdx)+" = ANY(m.labels)")
		args = append(args, labelFilter)
		argIdx++
	} else {
		switch view {
		case "trash":
			where = []string{"m.is_deleted = TRUE"}
		case "spam":
			where = append(where, "m.is_spam = TRUE")
		case "starred":
			where = append(where, "m.is_spam = FALSE", "m.is_starred = TRUE")
		case "archived":
			where = append(where, "m.is_spam = FALSE", "m.is_archived = TRUE")
		case "sent":
			where = append(where, "m.is_spam = FALSE", "m.folder = 'SENT'")
		case "all":
			where = append(where, "m.is_spam = FALSE")
		default:
			where = append(where, "m.is_archived = FALSE", "m.is_spam = FALSE", "m.folder = 'INBOX'")
		}
	}

	if accountID != "" {
		where = append(where, "m.account_id = $"+strconv.Itoa(argIdx))
		args = append(args, accountID)
		argIdx++
	} else if accountIDsRaw != "" {
		ids := make([]string, 0)
		for _, part := range strings.Split(accountIDsRaw, ",") {
			if p := strings.TrimSpace(part); p != "" {
				ids = append(ids, p)
			}
		}
		if len(ids) > 0 {
			where = append(where, "m.account_id = ANY($"+strconv.Itoa(argIdx)+"::text[])")
			args = append(args, ids)
			argIdx++
		}
	}
	if q != "" {
		// pg_trgm accelerated ILIKE substring search ("Holz" -> "Holzleiste")
		p := "$" + strconv.Itoa(argIdx)
		where = append(where, "(m.subject ILIKE "+p+" OR m.body_plain ILIKE "+p+" OR m.from_addr ILIKE "+p+" OR m.from_name ILIKE "+p+" OR m.snippet ILIKE "+p+" OR m.to_addrs_text ILIKE "+p+" OR array_to_string(m.labels, ' ') ILIKE "+p+")")
		args = append(args, sdk.LikePattern(q))
		argIdx++
	}
	offset, err := strconv.Atoi(r.URL.Query().Get("offset"))
	if err != nil || offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)

	sqlQuery := `
		SELECT m.id, m.account_id, a.email_address, a.color, m.folder,
		       m.from_addr, m.from_name, m.to_addrs, m.subject, m.snippet,
		       m.is_read, m.is_starred, m.is_deleted, m.is_archived, m.is_spam, COALESCE(m.llm_category,''), m.labels, m.has_attachments, m.received_at,m.possible_prompt_injection
		FROM mail_messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.received_at DESC,m.id DESC
		LIMIT $` + strconv.Itoa(argIdx) + " OFFSET $" + strconv.Itoa(argIdx+1)

	rows, err := s.db.Query(r.Context(), sqlQuery, args...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()

	out := make([]messageSummary, 0)
	for rows.Next() {
		var m messageSummary
		if err := rows.Scan(&m.ID, &m.AccountID, &m.AccountEmail, &m.AccountColor, &m.Folder,
			&m.FromAddr, &m.FromName, &m.ToAddrs, &m.Subject, &m.Snippet,
			&m.IsRead, &m.IsStarred, &m.IsDeleted, &m.IsArchived, &m.IsSpam, &m.LLMCategory, &m.Labels, &m.HasAttachments, &m.ReceivedAt, &m.Suspicious); err == nil {
			out = append(out, m)
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "query": q})
}

// The preview is returned only to an authenticated Core user. The assistant
// gets the same projection via its one-use read grant after approval.
func (s *Server) previewMessage(w http.ResponseWriter, r *http.Request) {
	var in sdk.ToolPreviewRequest
	claims := sdk.ClaimsFromContext(r.Context())
	if sdk.DecodeJSON(w, r, 1<<16, &in) != nil || in.ToolName != "mail.read_message" || claims.Subject == "" || claims.Subject != in.UserID {
		writeErr(w, 400, "invalid preview request")
		return
	}
	id, _ := in.Arguments["message_id"].(string)
	s.assistantMessage(w, r, id, true)
}

func (s *Server) assistantMessage(w http.ResponseWriter, r *http.Request, id string, preview bool) {
	var subject, body string
	err := s.db.QueryRow(r.Context(), `SELECT subject,COALESCE(NULLIF(body_plain,''),body_html,'') FROM mail_messages WHERE id=$1`, id).Scan(&subject, &body)
	if errors.Is(err, pgx.ErrNoRows) {
		writeErr(w, 404, "message not found")
		return
	}
	if err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	result := map[string]string{"message_id": id, "body": body}
	if preview {
		writeJSON(w, 200, sdk.ToolPreviewResponse{SummaryText: "E-Mail „" + sdk.TruncateRunes(subject, 120) + "“ lesen", PrivacyMode: "plaintext", PrivacyBadge: "Klartext", PreviewPayload: result})
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	if sdk.ClaimsFromContext(r.Context()).ModuleID == "core.assistant" {
		s.assistantMessage(w, r, r.PathValue("id"), false)
		return
	}
	id := r.PathValue("id")
	var detail struct {
		messageSummary
		Attachments  []attachmentDTO `json:"attachments"`
		AuthResults  json.RawMessage `json:"auth_results"`
		Enrichment   json.RawMessage `json:"enrichment,omitempty"`
		BccAddrs     []string        `json:"bcc_addrs"`
		MessageIDHdr string          `json:"message_id_hdr"`
		CcAddrs      []string        `json:"cc_addrs"`
		BodyPlain    string          `json:"body_plain"`
		BodyHTML     string          `json:"body_html"`
	}
	var rawBlobSHA string
	err := s.db.QueryRow(r.Context(), `
		SELECT m.id, m.account_id, a.email_address, a.color, m.folder,
		       m.from_addr, m.from_name, m.to_addrs, m.subject, m.snippet,
		       m.is_read, m.is_starred, m.is_deleted, m.is_archived, m.is_spam, COALESCE(m.llm_category,''), m.labels, m.has_attachments, m.received_at,m.possible_prompt_injection,
		       m.message_id_hdr, m.cc_addrs, m.body_plain, m.body_html,m.bcc_addrs, m.raw_blob_sha,
 json_build_object('spf',m.auth_spf,'dkim',m.auth_dkim,'dmarc',m.auth_dmarc),
 CASE WHEN m.enriched_at IS NOT NULL THEN json_build_object('category',m.llm_category,'summary',m.llm_summary,'labels',m.llm_labels,
 'possible_prompt_injection',m.possible_prompt_injection,'provider',m.llm_provider,'model',m.llm_model,'extracted',m.llm_extracted) END
		FROM mail_messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE m.id = $1
	`, id).Scan(
		&detail.ID, &detail.AccountID, &detail.AccountEmail, &detail.AccountColor, &detail.Folder,
		&detail.FromAddr, &detail.FromName, &detail.ToAddrs, &detail.Subject, &detail.Snippet,
		&detail.IsRead, &detail.IsStarred, &detail.IsDeleted, &detail.IsArchived, &detail.IsSpam, &detail.LLMCategory, &detail.Labels, &detail.HasAttachments, &detail.ReceivedAt, &detail.Suspicious,
		&detail.MessageIDHdr, &detail.CcAddrs, &detail.BodyPlain, &detail.BodyHTML, &detail.BccAddrs, &rawBlobSHA, &detail.AuthResults, &detail.Enrichment,
	)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, 500, "mail unavailable")
			return
		}
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}
	if sdk.ClaimsFromContext(r.Context()).ModuleID == "core.llm-sorter" {
		writeJSON(w, 200, map[string]string{"body_plain": detail.BodyPlain, "body_html": detail.BodyHTML})
		return
	}
	// Re-render rich sanitized HTML (styles, layout tables, cid: inline images)
	// directly from the immutable raw MIME blob when available so previously
	// synced emails render faithfully without requiring a re-sync.
	if rawBlobSHA != "" && s.blobDir != "" {
		if f, err := blob.Open(s.blobDir, rawBlobSHA); err == nil {
			raw, readErr := io.ReadAll(io.LimitReader(f, 25<<20))
			_ = f.Close()
			if readErr == nil && len(raw) > 0 {
				if rendered := htmlsafe.ExtractHTMLFromMIME(raw); rendered != "" {
					detail.BodyHTML = rendered
				}
			}
		}
	}
	detail.Attachments, err = s.attachments(r.Context(), id)
	if err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handlePatchMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		IsRead     *bool    `json:"is_read"`
		IsStarred  *bool    `json:"is_starred"`
		IsArchived *bool    `json:"is_archived"`
		IsDeleted  *bool    `json:"is_deleted"`
		IsSpam     *bool    `json:"is_spam"`
		Labels     []string `json:"labels"`
	}
	if err := sdk.DecodeJSON(w, r, 1<<20, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	var acc imapworker.Account
	var uid int64
	err := s.db.QueryRow(r.Context(), `
		SELECT CASE WHEN m.folder='INBOX' THEN m.imap_uid ELSE 0 END,m.uidvalidity, a.id, a.email_address, a.imap_host, a.imap_port, a.username, a.password_enc, a.sync_mode
		FROM mail_messages m JOIN mail_accounts a ON a.id = m.account_id
		WHERE m.id = $1
	`, id).Scan(&uid, &acc.UIDValidity, &acc.ID, &acc.EmailAddress, &acc.IMAPHost, &acc.IMAPPort, &acc.Username, &acc.PasswordEnc, &acc.SyncMode)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, 500, "mail unavailable")
			return
		}
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}

	_, err = s.db.Exec(r.Context(), `UPDATE mail_messages SET
is_read=COALESCE($2,is_read),is_starred=COALESCE($3,is_starred),
is_archived=COALESCE($4,is_archived),is_deleted=COALESCE($5,is_deleted),
is_spam=COALESCE($6,is_spam),
labels=COALESCE($7,labels) WHERE id=$1`, id, req.IsRead, req.IsStarred, req.IsArchived, req.IsDeleted, req.IsSpam, req.Labels)
	if err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	if s.workers != nil && (req.IsRead != nil || req.IsStarred != nil) {
		s.workers.QueueFlagUpdate(acc, uid, req.IsRead, req.IsStarred)
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": id})
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID   string                `json:"account_id"`
		To          []string              `json:"to"`
		Cc          []string              `json:"cc"`
		Bcc         []string              `json:"bcc"`
		Subject     string                `json:"subject"`
		BodyPlain   string                `json:"body_plain"`
		InReplyTo   string                `json:"in_reply_to"`
		Attachments []mailsmtp.Attachment `json:"attachments"`
	}
	if err := sdk.DecodeJSON(w, r, 16<<20, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	if err := mailsmtp.ValidateAttachments(req.Attachments); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	var acc mailsmtp.AccountConfig
	var enc string
	err := s.db.QueryRow(r.Context(), `
		SELECT smtp_host, smtp_port, username, password_enc, email_address, label
		FROM mail_accounts WHERE id = $1
	`, req.AccountID).Scan(&acc.Host, &acc.Port, &acc.Username, &enc, &acc.FromAddress, &acc.FromName)
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, 500, "mail unavailable")
			return
		}
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	pw, err := s.box.Decrypt(enc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "decrypt credentials failed")
		return
	}
	acc.Password = pw
	req.BodyPlain = sdk.CleanUTF8(req.BodyPlain)

	hashes := make([]string, len(req.Attachments))
	for i, f := range req.Attachments {
		hashes[i], err = blob.Write(s.blobDir, f.Data)
		if err != nil {
			writeErr(w, 500, "attachment storage unavailable")
			return
		}
	}
	msgID, err := s.submit(acc, mailsmtp.OutgoingMessage{
		Attachments: req.Attachments,
		To:          req.To,
		Cc:          req.Cc,
		Bcc:         req.Bcc,
		Subject:     req.Subject,
		BodyPlain:   req.BodyPlain,
		InReplyTo:   req.InReplyTo,
	})
	if err != nil {
		if errors.Is(err, mailsmtp.ErrInvalid) {
			writeErr(w, 400, "invalid sender, recipients or headers")
			return
		}
		writeErr(w, 502, "SMTP submission failed")
		return
	}

	// Record in local SENT folder.
	id := uuid.NewString()
	snippet := sdk.TruncateRunes(req.BodyPlain, 180)
	err = pgx.BeginFunc(r.Context(), s.db, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `
		INSERT INTO mail_messages (
			id, account_id, folder, imap_uid, message_id_hdr, in_reply_to,
			from_addr, from_name, to_addrs, to_addrs_text, cc_addrs,bcc_addrs,
			subject, snippet, body_plain, is_read, received_at,has_attachments
		) VALUES ($1,$2,'SENT',$3,$4,$5,$6,$7,COALESCE($8::text[],'{}'),$9,COALESCE($10::text[],'{}'),COALESCE($11::text[],'{}'),$12,$13,$14,TRUE,NOW(),$15)
	`, id, req.AccountID, time.Now().UnixNano(), msgID, req.InReplyTo,
			acc.FromAddress, acc.FromName, req.To, strings.Join(req.To, " "), req.Cc, req.Bcc,
			req.Subject, snippet, req.BodyPlain, len(req.Attachments) > 0)
		if err != nil {
			return err
		}
		for i, f := range req.Attachments {
			_, err = tx.Exec(r.Context(), `INSERT INTO mail_attachments(id,message_id,filename,content_type,size_bytes,blob_sha)
 VALUES($1,$2,$3,$4,$5,$6)`, uuid.NewString(), id, f.Filename, f.ContentType, len(f.Data), hashes[i])
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		writeErr(w, 500, "message sent but local copy unavailable")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"id": id, "message_id": msgID, "from": acc.FromAddress})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT id, name, enabled, priority, match_mode, conditions, actions, safety_mode
		FROM mail_rules ORDER BY priority ASC, created_at ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()
	out := make([]rules.Rule, 0)
	for rows.Next() {
		var r rules.Rule
		var cRaw, aRaw []byte
		if err := rows.Scan(&r.ID, &r.Name, &r.Enabled, &r.Priority, &r.MatchMode, &cRaw, &aRaw, &r.SafetyMode); err == nil {
			_ = json.Unmarshal(cRaw, &r.Conditions)
			_ = json.Unmarshal(aRaw, &r.Actions)
			out = append(out, r)
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": out})
}

func (s *Server) handleSaveRule(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name       *string           `json:"name"`
		Enabled    *bool             `json:"enabled"`
		Priority   *int              `json:"priority"`
		MatchMode  *string           `json:"match_mode"`
		Conditions []rules.Condition `json:"conditions"`
		Actions    *rules.Actions    `json:"actions"`
		SafetyMode *string           `json:"safety_mode"`
		ID         string            `json:"id"`
	}
	if err := sdk.DecodeJSON(w, r, 1<<20, &in); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	ctx := r.Context()
	rule := rules.Rule{ID: uuid.NewString(), Enabled: true, Priority: 100, MatchMode: "all", SafetyMode: "auto"}
	create := r.Method == http.MethodPost
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if !create {
			rule.ID = r.PathValue("id")
			err := tx.QueryRow(ctx, `SELECT name,enabled,priority,match_mode,conditions,actions,safety_mode
 FROM mail_rules WHERE id=$1 FOR UPDATE`, rule.ID).Scan(&rule.Name, &rule.Enabled, &rule.Priority, &rule.MatchMode, &rule.Conditions, &rule.Actions, &rule.SafetyMode)
			if err != nil {
				return err
			}
		}
		if in.Name != nil {
			rule.Name = strings.TrimSpace(*in.Name)
		}
		if in.Enabled != nil {
			rule.Enabled = *in.Enabled
		}
		if in.Priority != nil {
			rule.Priority = *in.Priority
		}
		if in.MatchMode != nil && *in.MatchMode != "" {
			rule.MatchMode = *in.MatchMode
		}
		if in.SafetyMode != nil && *in.SafetyMode != "" {
			rule.SafetyMode = *in.SafetyMode
		}
		if in.Conditions != nil {
			rule.Conditions = in.Conditions
		}
		if in.Actions != nil {
			rule.Actions = *in.Actions
		}
		if err := rule.Validate(); err != nil {
			return errValidation(err.Error())
		}
		sql := `UPDATE mail_rules SET name=$2,enabled=$3,priority=$4,match_mode=$5,conditions=$6,actions=$7,safety_mode=$8 WHERE id=$1`
		if create {
			sql = `INSERT INTO mail_rules(id,name,enabled,priority,match_mode,conditions,actions,safety_mode) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`
		}
		_, err := tx.Exec(ctx, sql, rule.ID, rule.Name, rule.Enabled, rule.Priority, rule.MatchMode, rule.Conditions, rule.Actions, rule.SafetyMode)
		return err
	})
	var validation errValidation
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		writeErr(w, 404, "rule not found")
	case errors.As(err, &validation):
		writeErr(w, 400, string(validation))
	case err != nil:
		writeErr(w, 500, "mail unavailable")
	case create:
		writeJSON(w, 201, rule)
	default:
		writeJSON(w, 200, rule)
	}
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.db.Exec(r.Context(), `DELETE FROM mail_rules WHERE id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleGlobalSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, http.StatusOK, sdk.SearchResponse{Query: q, Results: []sdk.SearchResult{}})
		return
	}
	like := sdk.LikePattern(q)
	rows, err := s.db.Query(r.Context(), `
		SELECT m.id, m.subject, m.from_addr, m.snippet, m.received_at,
		       GREATEST(similarity(m.subject, $1), similarity(m.body_plain, $1)) AS score
		FROM mail_messages m
		WHERE m.is_deleted = FALSE AND m.is_spam = FALSE
		  AND (m.subject ILIKE $2 OR m.body_plain ILIKE $2 OR m.from_addr ILIKE $2 OR m.from_name ILIKE $2 OR m.snippet ILIKE $2 OR m.to_addrs_text ILIKE $2 OR array_to_string(m.labels, ' ') ILIKE $2)
		ORDER BY score DESC, m.received_at DESC
		LIMIT 30
	`, q, like)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "mail unavailable")
		return
	}
	defer rows.Close()

	results := make([]sdk.SearchResult, 0)
	for rows.Next() {
		var id, subject, fromAddr, snippet string
		var ts time.Time
		var score float64
		if err := rows.Scan(&id, &subject, &fromAddr, &snippet, &ts, &score); err == nil {
			results = append(results, sdk.SearchResult{
				ModuleID:  "core.mail",
				ItemID:    id,
				Title:     subject,
				Subtitle:  fromAddr,
				Snippet:   snippet,
				DeepLink:  "homecore://mail/msg/" + id,
				Timestamp: ts,
				Score:     score,
			})
		}
	}
	if err := rows.Err(); err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	writeJSON(w, http.StatusOK, sdk.SearchResponse{Query: q, Results: results})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
