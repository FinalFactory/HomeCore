package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/imapworker"
	"github.com/homecore/homecore/modules/mail/internal/rules"
	mailsmtp "github.com/homecore/homecore/modules/mail/internal/smtp"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type Server struct {
	db      *pgxpool.Pool
	box     *crypto.Box
	workers *imapworker.Manager
	js      nats.JetStreamContext
}

func NewServer(db *pgxpool.Pool, box *crypto.Box, workers *imapworker.Manager, js nats.JetStreamContext) *Server {
	return &Server{db: db, box: box, workers: workers, js: js}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /accounts", s.handleListAccounts)
	mux.HandleFunc("POST /accounts", s.handleCreateAccount)
	mux.HandleFunc("DELETE /accounts/{id}", s.handleDeleteAccount)
	mux.HandleFunc("POST /accounts/{id}/sync", s.handleTriggerSync)

	mux.HandleFunc("GET /messages", s.handleListMessages)
	mux.HandleFunc("GET /messages/{id}", s.handleGetMessage)
	mux.HandleFunc("PATCH /messages/{id}", s.handlePatchMessage)
	mux.HandleFunc("POST /send", s.handleSend)

	mux.HandleFunc("GET /rules", s.handleListRules)
	mux.HandleFunc("POST /rules", s.handleCreateRule)
	mux.HandleFunc("DELETE /rules/{id}", s.handleDeleteRule)

	mux.HandleFunc("GET /search", s.handleGlobalSearch)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "module": "core.mail"})
}

type accountDTO struct {
	ID           string     `json:"id"`
	Label        string     `json:"label"`
	EmailAddress string     `json:"email_address"`
	Color        string     `json:"color"`
	Provider     string     `json:"provider"`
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
		SELECT a.id, a.label, a.email_address, a.color, a.provider,
		       a.imap_host, a.imap_port, a.smtp_host, a.smtp_port,
		       a.username, a.sync_mode, a.enabled, a.last_sync_at, a.last_error,
		       COALESCE((SELECT COUNT(*) FROM mail_messages m WHERE m.account_id = a.id AND m.is_read = FALSE AND m.is_deleted = FALSE AND m.is_archived = FALSE), 0)
		FROM mail_accounts a ORDER BY a.created_at ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()
	out := make([]accountDTO, 0)
	for rows.Next() {
		var a accountDTO
		if err := rows.Scan(&a.ID, &a.Label, &a.EmailAddress, &a.Color, &a.Provider,
			&a.IMAPHost, &a.IMAPPort, &a.SMTPHost, &a.SMTPPort,
			&a.Username, &a.SyncMode, &a.Enabled, &a.LastSyncAt, &a.LastError, &a.UnreadCount); err == nil {
			out = append(out, a)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": out})
}

func (s *Server) handleCreateAccount(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Label        string `json:"label"`
		EmailAddress string `json:"email_address"`
		Color        string `json:"color"`
		Provider     string `json:"provider"`
		IMAPHost     string `json:"imap_host"`
		IMAPPort     int    `json:"imap_port"`
		SMTPHost     string `json:"smtp_host"`
		SMTPPort     int    `json:"smtp_port"`
		Username     string `json:"username"`
		Password     string `json:"password"`
		SyncMode     string `json:"sync_mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	req.EmailAddress = strings.TrimSpace(req.EmailAddress)
	if req.EmailAddress == "" || req.Password == "" {
		writeErr(w, http.StatusBadRequest, "email_address and password are required")
		return
	}
	if req.Provider == "gmail" {
		if req.IMAPHost == "" {
			req.IMAPHost = "imap.gmail.com"
		}
		if req.IMAPPort == 0 {
			req.IMAPPort = 993
		}
		if req.SMTPHost == "" {
			req.SMTPHost = "smtp.gmail.com"
		}
		if req.SMTPPort == 0 {
			req.SMTPPort = 465
		}
	}
	if req.IMAPHost == "" || req.SMTPHost == "" {
		writeErr(w, http.StatusBadRequest, "imap_host and smtp_host are required")
		return
	}
	if req.IMAPPort == 0 {
		req.IMAPPort = 993
	}
	if req.SMTPPort == 0 {
		req.SMTPPort = 465
	}
	if req.Username == "" {
		req.Username = req.EmailAddress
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

	enc, err := s.box.Encrypt(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	id := uuid.NewString()
	_, err = s.db.Exec(r.Context(), `
		INSERT INTO mail_accounts (
			id, label, email_address, color, provider,
			imap_host, imap_port, smtp_host, smtp_port,
			username, password_enc, sync_mode, enabled
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,TRUE)
	`, id, req.Label, req.EmailAddress, req.Color, req.Provider,
		req.IMAPHost, req.IMAPPort, req.SMTPHost, req.SMTPPort,
		req.Username, enc, req.SyncMode)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.workers.Reconcile(r.Context())
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "email_address": req.EmailAddress})
}

func (s *Server) handleDeleteAccount(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.db.Exec(r.Context(), `DELETE FROM mail_accounts WHERE id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.workers.Reconcile(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleTriggerSync(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.workers.TriggerSync(id)
	writeJSON(w, http.StatusAccepted, map[string]any{"syncing": id})
}

type messageSummary struct {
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
	IsArchived     bool      `json:"is_archived"`
	Labels         []string  `json:"labels"`
	HasAttachments bool      `json:"has_attachments"`
	ReceivedAt     time.Time `json:"received_at"`
}

func (s *Server) handleListMessages(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	accountID := strings.TrimSpace(r.URL.Query().Get("account_id"))
	view := strings.TrimSpace(r.URL.Query().Get("view")) // inbox | starred | archived | sent | all
	limit := 50
	if l, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && l > 0 && l <= 200 {
		limit = l
	}

	args := []any{}
	where := []string{"m.is_deleted = FALSE"}
	argIdx := 1

	switch view {
	case "starred":
		where = append(where, "m.is_starred = TRUE")
	case "archived":
		where = append(where, "m.is_archived = TRUE")
	case "sent":
		where = append(where, "m.folder = 'SENT'")
	case "all":
	default:
		where = append(where, "m.is_archived = FALSE", "m.folder = 'INBOX'")
	}

	if accountID != "" {
		where = append(where, "m.account_id = $"+strconv.Itoa(argIdx))
		args = append(args, accountID)
		argIdx++
	}
	if q != "" {
		// pg_trgm accelerated ILIKE substring search ("Holz" -> "Holzleiste")
		p := "$" + strconv.Itoa(argIdx)
		where = append(where, "(m.subject ILIKE "+p+" OR m.body_plain ILIKE "+p+" OR m.from_addr ILIKE "+p+" OR m.to_addrs_text ILIKE "+p+")")
		args = append(args, "%"+q+"%")
		argIdx++
	}
	args = append(args, limit)

	sqlQuery := `
		SELECT m.id, m.account_id, a.email_address, a.color, m.folder,
		       m.from_addr, m.from_name, m.to_addrs, m.subject, m.snippet,
		       m.is_read, m.is_starred, m.is_archived, m.labels, m.has_attachments, m.received_at
		FROM mail_messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE ` + strings.Join(where, " AND ") + `
		ORDER BY m.received_at DESC
		LIMIT $` + strconv.Itoa(argIdx)

	rows, err := s.db.Query(r.Context(), sqlQuery, args...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer rows.Close()

	out := make([]messageSummary, 0)
	for rows.Next() {
		var m messageSummary
		if err := rows.Scan(&m.ID, &m.AccountID, &m.AccountEmail, &m.AccountColor, &m.Folder,
			&m.FromAddr, &m.FromName, &m.ToAddrs, &m.Subject, &m.Snippet,
			&m.IsRead, &m.IsStarred, &m.IsArchived, &m.Labels, &m.HasAttachments, &m.ReceivedAt); err == nil {
			out = append(out, m)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": out, "query": q})
}

func (s *Server) handleGetMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var detail struct {
		messageSummary
		MessageIDHdr string   `json:"message_id_hdr"`
		CcAddrs      []string `json:"cc_addrs"`
		BodyPlain    string   `json:"body_plain"`
		BodyHTML     string   `json:"body_html"`
	}
	err := s.db.QueryRow(r.Context(), `
		SELECT m.id, m.account_id, a.email_address, a.color, m.folder,
		       m.from_addr, m.from_name, m.to_addrs, m.subject, m.snippet,
		       m.is_read, m.is_starred, m.is_archived, m.labels, m.has_attachments, m.received_at,
		       m.message_id_hdr, m.cc_addrs, m.body_plain, m.body_html
		FROM mail_messages m
		JOIN mail_accounts a ON a.id = m.account_id
		WHERE m.id = $1
	`, id).Scan(
		&detail.ID, &detail.AccountID, &detail.AccountEmail, &detail.AccountColor, &detail.Folder,
		&detail.FromAddr, &detail.FromName, &detail.ToAddrs, &detail.Subject, &detail.Snippet,
		&detail.IsRead, &detail.IsStarred, &detail.IsArchived, &detail.Labels, &detail.HasAttachments, &detail.ReceivedAt,
		&detail.MessageIDHdr, &detail.CcAddrs, &detail.BodyPlain, &detail.BodyHTML,
	)
	if err != nil {
		writeErr(w, http.StatusNotFound, "message not found")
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
		Labels     []string `json:"labels"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	var acc imapworker.Account
	var uid int64
	err := s.db.QueryRow(r.Context(), `
		SELECT m.imap_uid, a.id, a.email_address, a.imap_host, a.imap_port, a.username, a.password_enc, a.sync_mode
		FROM mail_messages m JOIN mail_accounts a ON a.id = m.account_id
		WHERE m.id = $1
	`, id).Scan(&uid, &acc.ID, &acc.EmailAddress, &acc.IMAPHost, &acc.IMAPPort, &acc.Username, &acc.PasswordEnc, &acc.SyncMode)
	if err != nil {
		writeErr(w, http.StatusNotFound, "message not found")
		return
	}

	if req.IsRead != nil {
		_, _ = s.db.Exec(r.Context(), `UPDATE mail_messages SET is_read = $1 WHERE id = $2`, *req.IsRead, id)
	}
	if req.IsStarred != nil {
		_, _ = s.db.Exec(r.Context(), `UPDATE mail_messages SET is_starred = $1 WHERE id = $2`, *req.IsStarred, id)
	}
	if req.IsArchived != nil {
		_, _ = s.db.Exec(r.Context(), `UPDATE mail_messages SET is_archived = $1 WHERE id = $2`, *req.IsArchived, id)
	}
	if req.IsDeleted != nil {
		_, _ = s.db.Exec(r.Context(), `UPDATE mail_messages SET is_deleted = $1 WHERE id = $2`, *req.IsDeleted, id)
	}
	if req.Labels != nil {
		_, _ = s.db.Exec(r.Context(), `UPDATE mail_messages SET labels = $1 WHERE id = $2`, req.Labels, id)
	}

	// Best-effort two-way upstream IMAP flag sync in background.
	if req.IsRead != nil || req.IsStarred != nil {
		go func() {
			_ = s.workers.PushFlagUpdate(r.Context(), acc, uid, req.IsRead, req.IsStarred)
		}()
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": id})
}

func (s *Server) handleSend(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AccountID string   `json:"account_id"`
		To        []string `json:"to"`
		Cc        []string `json:"cc"`
		Subject   string   `json:"subject"`
		BodyPlain string   `json:"body_plain"`
		InReplyTo string   `json:"in_reply_to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}

	var acc mailsmtp.AccountConfig
	var enc string
	err := s.db.QueryRow(r.Context(), `
		SELECT smtp_host, smtp_port, username, password_enc, email_address, label
		FROM mail_accounts WHERE id = $1
	`, req.AccountID).Scan(&acc.Host, &acc.Port, &acc.Username, &enc, &acc.FromAddress, &acc.FromName)
	if err != nil {
		writeErr(w, http.StatusNotFound, "account not found")
		return
	}
	pw, err := s.box.Decrypt(enc)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "decrypt credentials failed")
		return
	}
	acc.Password = pw

	msgID, err := mailsmtp.Send(acc, mailsmtp.OutgoingMessage{
		To:        req.To,
		Cc:        req.Cc,
		Subject:   req.Subject,
		BodyPlain: req.BodyPlain,
		InReplyTo: req.InReplyTo,
	})
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}

	// Record in local SENT folder.
	id := uuid.NewString()
	snippet := req.BodyPlain
	if len(snippet) > 180 {
		snippet = snippet[:180] + "…"
	}
	_, _ = s.db.Exec(r.Context(), `
		INSERT INTO mail_messages (
			id, account_id, folder, imap_uid, message_id_hdr, in_reply_to,
			from_addr, from_name, to_addrs, to_addrs_text, cc_addrs,
			subject, snippet, body_plain, is_read, received_at
		) VALUES ($1,$2,'SENT',$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,TRUE,NOW())
	`, id, req.AccountID, time.Now().UnixNano(), msgID, req.InReplyTo,
		acc.FromAddress, acc.FromName, req.To, strings.Join(req.To, " "), req.Cc,
		req.Subject, snippet, req.BodyPlain)

	writeJSON(w, http.StatusOK, map[string]any{"id": id, "message_id": msgID, "from": acc.FromAddress})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	rows, err := s.db.Query(r.Context(), `
		SELECT id, name, enabled, priority, match_mode, conditions, actions, safety_mode
		FROM mail_rules ORDER BY priority ASC, created_at ASC
	`)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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
	writeJSON(w, http.StatusOK, map[string]any{"rules": out})
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var req rules.Rule
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if req.Name == "" || len(req.Conditions) == 0 {
		writeErr(w, http.StatusBadRequest, "name and at least one condition are required")
		return
	}
	req.ID = uuid.NewString()
	if req.MatchMode == "" {
		req.MatchMode = "all"
	}
	if req.SafetyMode == "" {
		req.SafetyMode = "auto"
	}
	if req.Priority == 0 {
		req.Priority = 100
	}
	cRaw, _ := json.Marshal(req.Conditions)
	aRaw, _ := json.Marshal(req.Actions)
	_, err := s.db.Exec(r.Context(), `
		INSERT INTO mail_rules (id, name, enabled, priority, match_mode, conditions, actions, safety_mode)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
	`, req.ID, req.Name, true, req.Priority, req.MatchMode, cRaw, aRaw, req.SafetyMode)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, req)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, err := s.db.Exec(r.Context(), `DELETE FROM mail_rules WHERE id = $1`, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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
	like := "%" + q + "%"
	rows, err := s.db.Query(r.Context(), `
		SELECT m.id, m.subject, m.from_addr, m.snippet, m.received_at,
		       GREATEST(similarity(m.subject, $1), similarity(m.body_plain, $1)) AS score
		FROM mail_messages m
		WHERE m.is_deleted = FALSE
		  AND (m.subject ILIKE $2 OR m.body_plain ILIKE $2 OR m.from_addr ILIKE $2 OR m.to_addrs_text ILIKE $2)
		ORDER BY score DESC, m.received_at DESC
		LIMIT 30
	`, q, like)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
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
				DeepLink:  "/mail?msg=" + id,
				Timestamp: ts,
				Score:     score,
			})
		}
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
