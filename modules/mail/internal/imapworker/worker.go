package imapworker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/rules"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/microcosm-cc/bluemonday"
	"github.com/nats-io/nats.go"
)

type Account struct {
	ID           string
	Label        string
	EmailAddress string
	IMAPHost     string
	IMAPPort     int
	Username     string
	PasswordEnc  string
	SyncMode     string
	LastUID      int64
}

type Manager struct {
	db        *pgxpool.Pool
	box       *crypto.Box
	js        nats.JetStreamContext
	blobDir   string
	sanitizer *bluemonday.Policy

	mu      sync.Mutex
	workers map[string]context.CancelFunc
	trigger map[string]chan struct{}
}

func NewManager(db *pgxpool.Pool, box *crypto.Box, js nats.JetStreamContext, blobDir string) *Manager {
	_ = os.MkdirAll(blobDir, 0o750)
	return &Manager{
		db:        db,
		box:       box,
		js:        js,
		blobDir:   blobDir,
		sanitizer: bluemonday.UGCPolicy(),
		workers:   make(map[string]context.CancelFunc),
		trigger:   make(map[string]chan struct{}),
	}
}

// Reconcile ensures every enabled account has an active IMAP IDLE goroutine.
func (m *Manager) Reconcile(ctx context.Context) error {
	rows, err := m.db.Query(ctx, `
		SELECT id, label, email_address, imap_host, imap_port, username, password_enc, sync_mode, last_uid
		FROM mail_accounts WHERE enabled = TRUE
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	active := make(map[string]Account)
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Label, &a.EmailAddress, &a.IMAPHost, &a.IMAPPort, &a.Username, &a.PasswordEnc, &a.SyncMode, &a.LastUID); err == nil {
			active[a.ID] = a
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	for id, cancel := range m.workers {
		if _, ok := active[id]; !ok {
			cancel()
			delete(m.workers, id)
			delete(m.trigger, id)
		}
	}
	for id, acc := range active {
		if _, running := m.workers[id]; !running {
			wctx, cancel := context.WithCancel(ctx)
			ch := make(chan struct{}, 1)
			m.workers[id] = cancel
			m.trigger[id] = ch
			go m.runWorker(wctx, acc, ch)
		}
	}
	return nil
}

func (m *Manager) TriggerSync(accountID string) {
	m.mu.Lock()
	ch := m.trigger[accountID]
	m.mu.Unlock()
	if ch != nil {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for id, cancel := range m.workers {
		cancel()
		delete(m.workers, id)
		delete(m.trigger, id)
	}
}

func (m *Manager) runWorker(ctx context.Context, acc Account, syncNow <-chan struct{}) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		err := m.runSession(ctx, &acc, syncNow)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[mail:%s] imap session error: %v (retrying in %s)", acc.EmailAddress, err, backoff)
			_, _ = m.db.Exec(ctx, `UPDATE mail_accounts SET last_error = $1 WHERE id = $2`, err.Error(), acc.ID)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			if backoff < 60*time.Second {
				backoff *= 2
			}
		case <-syncNow:
			backoff = 2 * time.Second
		}
	}
}

func (m *Manager) runSession(ctx context.Context, acc *Account, syncNow <-chan struct{}) error {
	password, err := m.box.Decrypt(acc.PasswordEnc)
	if err != nil {
		return fmt.Errorf("decrypt password: %w", err)
	}

	updates := make(chan struct{}, 4)
	opts := &imapclient.Options{
		UnilateralDataHandler: &imapclient.UnilateralDataHandler{
			Mailbox: func(data *imapclient.UnilateralDataMailbox) {
				if data.NumMessages != nil {
					select {
					case updates <- struct{}{}:
					default:
					}
				}
			},
		},
	}

	addr := net.JoinHostPort(acc.IMAPHost, fmt.Sprintf("%d", acc.IMAPPort))
	c, err := imapclient.DialTLS(addr, opts)
	if err != nil {
		return fmt.Errorf("dial tls %s: %w", addr, err)
	}
	defer c.Close()

	if err := c.Login(acc.Username, password).Wait(); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		return fmt.Errorf("select INBOX: %w", err)
	}

	// Clear previous error & run initial incremental sync.
	_, _ = m.db.Exec(ctx, `UPDATE mail_accounts SET last_error = '' WHERE id = $1`, acc.ID)
	if err := m.syncNewMessages(ctx, c, acc); err != nil {
		return err
	}

	// Enter IMAP IDLE loop (renews every 20 minutes per RFC 2177).
	for {
		idleCmd, err := c.Idle()
		if err != nil {
			// Fallback to polling if server doesn't support IDLE.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-syncNow:
			case <-time.After(30 * time.Second):
			}
			if err := m.syncNewMessages(ctx, c, acc); err != nil {
				return err
			}
			continue
		}

		renew := time.NewTimer(20 * time.Minute)
		var exitErr error
		select {
		case <-ctx.Done():
			_ = idleCmd.Close()
			renew.Stop()
			return ctx.Err()
		case <-updates:
			exitErr = idleCmd.Close()
		case <-syncNow:
			exitErr = idleCmd.Close()
		case <-renew.C:
			exitErr = idleCmd.Close()
		}
		renew.Stop()
		if exitErr != nil {
			return fmt.Errorf("idle close: %w", exitErr)
		}
		if err := m.syncNewMessages(ctx, c, acc); err != nil {
			return err
		}
	}
}

func (m *Manager) syncNewMessages(ctx context.Context, c *imapclient.Client, acc *Account) error {
	// Reload latest last_uid from DB.
	_ = m.db.QueryRow(ctx, `SELECT last_uid FROM mail_accounts WHERE id = $1`, acc.ID).Scan(&acc.LastUID)

	var uidSet imap.UIDSet
	uidSet.AddRange(imap.UID(acc.LastUID+1), 0)

	fetchOpts := &imap.FetchOptions{
		UID:   true,
		Flags: true,
		BodySection: []*imap.FetchItemBodySection{
			{Peek: true},
		},
	}

	msgs, err := c.Fetch(uidSet, fetchOpts).Collect()
	if err != nil {
		return fmt.Errorf("fetch uids > %d: %w", acc.LastUID, err)
	}

	activeRules := m.loadRules(ctx)
	maxUID := acc.LastUID

	for _, msg := range msgs {
		uid := int64(msg.UID)
		if uid <= acc.LastUID {
			continue
		}
		if uid > maxUID {
			maxUID = uid
		}
		var raw []byte
		for _, sec := range msg.BodySection {
			raw = sec
			break
		}
		if len(raw) == 0 {
			continue
		}
		isRead := slices.Contains(msg.Flags, imap.FlagSeen)
		isStarred := slices.Contains(msg.Flags, imap.FlagFlagged)

		if err := m.ingestMessage(ctx, acc, uid, raw, isRead, isStarred, activeRules); err != nil {
			log.Printf("[mail:%s] ingest uid %d failed: %v", acc.EmailAddress, uid, err)
		}
	}

	_, _ = m.db.Exec(ctx,
		`UPDATE mail_accounts SET last_uid = $1, last_sync_at = NOW(), last_error = '' WHERE id = $2`,
		maxUID, acc.ID,
	)
	acc.LastUID = maxUID
	return nil
}

func (m *Manager) ingestMessage(ctx context.Context, acc *Account, uid int64, raw []byte, isRead, isStarred bool, activeRules []rules.Rule) error {
	sha := m.writeBlob(raw)

	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("parse mime: %w", err)
	}
	hdr := mr.Header
	subject, _ := hdr.Subject()
	date, err := hdr.Date()
	if err != nil || date.IsZero() {
		date = time.Now().UTC()
	}
	msgIDHdr, _ := hdr.MessageID()
	inReplyToList, _ := hdr.MsgIDList("In-Reply-To")
	inReplyTo := ""
	if len(inReplyToList) > 0 {
		inReplyTo = inReplyToList[0]
	}

	var fromAddr, fromName string
	if fromList, err := hdr.AddressList("From"); err == nil && len(fromList) > 0 {
		fromAddr = fromList[0].Address
		fromName = fromList[0].Name
	}
	toAddrs := extractAddrs(hdr, "To")
	if len(toAddrs) == 0 {
		toAddrs = []string{acc.EmailAddress}
	}
	ccAddrs := extractAddrs(hdr, "Cc")

	var bodyPlain, bodyHTML strings.Builder
	type attachRec struct {
		filename    string
		contentType string
		size        int64
		sha         string
	}
	var attachments []attachRec

	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			ct, _, _ := h.ContentType()
			data, _ := io.ReadAll(io.LimitReader(p.Body, 5<<20))
			if strings.HasPrefix(ct, "text/html") {
				bodyHTML.WriteString(m.sanitizer.Sanitize(string(data)))
			} else if strings.HasPrefix(ct, "text/plain") {
				bodyPlain.Write(data)
			}
		case *mail.AttachmentHeader:
			fn, _ := h.Filename()
			ct, _, _ := h.ContentType()
			data, _ := io.ReadAll(io.LimitReader(p.Body, 25<<20))
			if fn == "" {
				fn = "attachment.bin"
			}
			attachments = append(attachments, attachRec{
				filename:    fn,
				contentType: ct,
				size:        int64(len(data)),
				sha:         m.writeBlob(data),
			})
		}
	}

	plain := strings.TrimSpace(bodyPlain.String())
	if plain == "" && bodyHTML.Len() > 0 {
		plain = strings.TrimSpace(bluemonday.StrictPolicy().Sanitize(bodyHTML.String()))
	}
	snippet := plain
	if len(snippet) > 180 {
		snippet = snippet[:180] + "…"
	}

	// Evaluate Tier-1 deterministic rules.
	outcome := rules.Evaluate(activeRules, rules.MessageInput{
		AccountEmail:  acc.EmailAddress,
		From:          fromAddr,
		To:            strings.Join(toAddrs, ", "),
		Subject:       subject,
		Body:          plain,
		HasAttachment: len(attachments) > 0,
	})
	if outcome.MarkRead {
		isRead = true
	}
	if outcome.Star {
		isStarred = true
	}
	labels := outcome.Labels
	if labels == nil {
		labels = []string{}
	}

	threadKey := inReplyTo
	if threadKey == "" {
		threadKey = msgIDHdr
	}
	if threadKey == "" {
		threadKey = strings.ToLower(strings.TrimSpace(strings.TrimPrefix(subject, "Re:")))
	}

	id := uuid.NewString()
	tag, err := m.db.Exec(ctx, `
		INSERT INTO mail_messages (
			id, account_id, folder, imap_uid, message_id_hdr, in_reply_to, thread_key,
			from_addr, from_name, to_addrs, to_addrs_text, cc_addrs,
			subject, snippet, body_plain, body_html,
			is_read, is_starred, is_archived, labels, has_attachments, raw_blob_sha, received_at
		) VALUES (
			$1, $2, 'INBOX', $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14, $15,
			$16, $17, $18, $19, $20, $21, $22
		) ON CONFLICT (account_id, folder, imap_uid) DO NOTHING
	`,
		id, acc.ID, uid, msgIDHdr, inReplyTo, threadKey,
		fromAddr, fromName, toAddrs, strings.Join(toAddrs, " "), ccAddrs,
		subject, snippet, plain, bodyHTML.String(),
		isRead, isStarred, outcome.Archive, labels, len(attachments) > 0, sha, date,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil // already synced
	}

	for _, att := range attachments {
		_, _ = m.db.Exec(ctx, `
			INSERT INTO mail_attachments (id, message_id, filename, content_type, size_bytes, blob_sha)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, uuid.NewString(), id, att.filename, att.contentType, att.size, att.sha)
	}

	// Publish mail.received & instant Android/Web push via NATS JetStream.
	if m.js != nil {
		if env, err := sdk.NewEnvelope(uuid.NewString(), sdk.SubjectMailReceived, "core.mail", sdk.MailReceivedEvent{
			MessageID:   id,
			AccountID:   acc.ID,
			AccountAddr: acc.EmailAddress,
			From:        fromAddr,
			To:          toAddrs,
			Subject:     subject,
			Snippet:     snippet,
			HasAttach:   len(attachments) > 0,
			Labels:      labels,
			ReceivedAt:  date,
		}); err == nil {
			_, _ = m.js.Publish(sdk.SubjectMailReceived, env)
		}

		if !isRead && !outcome.SuppressPush && time.Since(date) < 10*time.Minute {
			prio := "normal"
			if outcome.NotifyHigh {
				prio = "high"
			}
			sender := fromName
			if sender == "" {
				sender = fromAddr
			}
			if env, err := sdk.NewEnvelope(uuid.NewString(), sdk.SubjectNotifyPush, "core.mail", sdk.PushNotificationEvent{
				ModuleID: "core.mail",
				Title:    sender,
				Body:     subject,
				DeepLink: "homecore://mail/msg/" + id,
				Priority: prio,
				Meta: map[string]string{
					"account": acc.EmailAddress,
					"msg_id":  id,
				},
			}); err == nil {
				_, _ = m.js.Publish(sdk.SubjectNotifyPush, env)
			}
		}
	}
	return nil
}

// PushFlagUpdate syncs read/star flags back to upstream IMAP when sync_mode allows two-way sync.
func (m *Manager) PushFlagUpdate(ctx context.Context, acc Account, uid int64, isRead *bool, isStarred *bool) error {
	if acc.SyncMode != "two_way" && acc.SyncMode != "two_way_keep_archive" {
		return nil
	}
	if uid <= 0 {
		return nil
	}
	password, err := m.box.Decrypt(acc.PasswordEnc)
	if err != nil {
		return err
	}
	addr := net.JoinHostPort(acc.IMAPHost, fmt.Sprintf("%d", acc.IMAPPort))
	c, err := imapclient.DialTLS(addr, nil)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Login(acc.Username, password).Wait(); err != nil {
		return err
	}
	if _, err := c.Select("INBOX", nil).Wait(); err != nil {
		return err
	}
	uidSet := imap.UIDSetNum(imap.UID(uid))
	if isRead != nil {
		op := imap.StoreFlagsDel
		if *isRead {
			op = imap.StoreFlagsAdd
		}
		if err := c.Store(uidSet, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}, nil).Close(); err != nil {
			return err
		}
	}
	if isStarred != nil {
		op := imap.StoreFlagsDel
		if *isStarred {
			op = imap.StoreFlagsAdd
		}
		if err := c.Store(uidSet, &imap.StoreFlags{Op: op, Silent: true, Flags: []imap.Flag{imap.FlagFlagged}}, nil).Close(); err != nil {
			return err
		}
	}
	return nil
}

func (m *Manager) loadRules(ctx context.Context) []rules.Rule {
	rows, err := m.db.Query(ctx, `
		SELECT id, name, enabled, priority, match_mode, conditions, actions, safety_mode
		FROM mail_rules WHERE enabled = TRUE ORDER BY priority ASC
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []rules.Rule
	for rows.Next() {
		var r rules.Rule
		var condRaw, actRaw []byte
		if err := rows.Scan(&r.ID, &r.Name, &r.Enabled, &r.Priority, &r.MatchMode, &condRaw, &actRaw, &r.SafetyMode); err == nil {
			_ = json.Unmarshal(condRaw, &r.Conditions)
			_ = json.Unmarshal(actRaw, &r.Actions)
			out = append(out, r)
		}
	}
	return out
}

func (m *Manager) writeBlob(data []byte) string {
	sum := sha256.Sum256(data)
	hexHash := hex.EncodeToString(sum[:])
	dir := filepath.Join(m.blobDir, hexHash[:2])
	_ = os.MkdirAll(dir, 0o750)
	p := filepath.Join(dir, hexHash)
	if _, err := os.Stat(p); os.IsNotExist(err) {
		_ = os.WriteFile(p, data, 0o640)
	}
	return hexHash
}

func extractAddrs(hdr mail.Header, key string) []string {
	list, err := hdr.AddressList(key)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		if a.Address != "" {
			out = append(out, a.Address)
		}
	}
	return out
}
