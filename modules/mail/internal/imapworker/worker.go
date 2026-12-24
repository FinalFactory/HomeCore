package imapworker

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"mime"
	"net"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	_ "github.com/emersion/go-message/charset"
	"github.com/emersion/go-message/mail"
	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/blob"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/htmlsafe"
	"github.com/homecore/homecore/modules/mail/internal/rules"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/microcosm-cc/bluemonday"
	"github.com/nats-io/nats.go"
)

type Account struct {
	ID                                  string
	Label                               string
	EmailAddress                        string
	IMAPHost                            string
	IMAPPort                            int
	Username                            string
	PasswordEnc                         string
	SyncMode                            string
	LastUID, UIDValidity, BackfillUntil int64
	InitialSince                        *time.Time
	Provider                            string
}

type workerConfig struct {
	IMAPHost    string
	IMAPPort    int
	Username    string
	PasswordEnc string
	SyncMode    string
	Provider    string
}

type Manager struct {
	rootCtx     context.Context
	cancel      context.CancelFunc
	wg          sync.WaitGroup
	stopped     bool
	run         func(context.Context, Account, <-chan struct{})
	wake        chan struct{}
	reconcileMu sync.Mutex
	db          *pgxpool.Pool
	box         *crypto.Box
	js          nats.JetStreamContext
	blobDir     string

	mu      sync.Mutex
	workers map[string]context.CancelFunc
	trigger map[string]chan struct{}
	configs map[string]workerConfig
}

func NewManager(rootCtx context.Context, db *pgxpool.Pool, box *crypto.Box, js nats.JetStreamContext, blobDir string) *Manager {
	_ = os.MkdirAll(blobDir, 0o750)
	rootCtx, cancel := context.WithCancel(rootCtx)
	m := &Manager{
		rootCtx:   rootCtx,
		cancel:    cancel,
		wake:      make(chan struct{}, 1),
		db:        db,
		box:       box,
		js:        js,
		blobDir:   blobDir,
		workers:   make(map[string]context.CancelFunc),
		trigger:   make(map[string]chan struct{}),
		configs:   make(map[string]workerConfig),
	}
	m.run = m.runWorker
	if js != nil {
		m.wg.Go(func() { m.publishLoop(rootCtx) })
		m.wg.Go(func() { m.consumeEnrichment(rootCtx) })
	}
	return m
}

// Reconcile ensures every enabled account has an active IMAP IDLE goroutine.
func (m *Manager) Reconcile(queryCtx context.Context) error {
	m.reconcileMu.Lock()
	defer m.reconcileMu.Unlock()
	rows, err := m.db.Query(queryCtx, `
		SELECT id, label, email_address, imap_host, imap_port, username, password_enc, sync_mode, last_uid,provider
		FROM mail_accounts WHERE enabled = TRUE
	`)
	if err != nil {
		return err
	}
	defer rows.Close()

	active := make(map[string]Account)
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Label, &a.EmailAddress, &a.IMAPHost, &a.IMAPPort, &a.Username, &a.PasswordEnc, &a.SyncMode, &a.LastUID, &a.Provider); err != nil {
			return err
		}
		active[a.ID] = a
	}
	if err := rows.Err(); err != nil {
		return err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.stopped {
		return context.Canceled
	}
	for id, cancel := range m.workers {
		acc, ok := active[id]
		cfg := workerConfig{acc.IMAPHost, acc.IMAPPort, acc.Username, acc.PasswordEnc, acc.SyncMode, acc.Provider}
		if !ok || m.configs[id] != cfg {
			cancel()
			delete(m.workers, id)
			delete(m.trigger, id)
			delete(m.configs, id)
		}
	}
	for id, acc := range active {
		if _, running := m.workers[id]; !running {
			wctx, cancel := context.WithCancel(m.rootCtx)
			ch := make(chan struct{}, 1)
			m.workers[id] = cancel
			m.trigger[id] = ch
			m.configs[id] = workerConfig{acc.IMAPHost, acc.IMAPPort, acc.Username, acc.PasswordEnc, acc.SyncMode, acc.Provider}
			m.wg.Go(func() { m.run(wctx, acc, ch) })
		}
	}
	return nil
}

func (m *Manager) TriggerSync(accountID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	wakeWorker(m.trigger[accountID])
}

func (m *Manager) TriggerAll() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, ch := range m.trigger {
		wakeWorker(ch)
	}
	return len(m.trigger)
}

func wakeWorker(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (m *Manager) StopAll() {
	m.mu.Lock()
	m.stopped = true
	m.cancel()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) QueueFlagUpdate(acc Account, uid int64, read, starred *bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.stopped {
		return
	}
	m.wg.Go(func() {
		if err := m.PushFlagUpdate(acc, uid, read, starred); err != nil {
			log.Printf("push flags: %v", err)
		}
	})
}

func dial(ctx context.Context, acc Account, opts *imapclient.Options) (*imapclient.Client, func(), error) {
	if acc.IMAPPort != 993 {
		return nil, nil, errors.New("invalid IMAP port")
	}
	addr := net.JoinHostPort(acc.IMAPHost, "993")
	conn, err := (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	secure := tls.Client(conn, &tls.Config{ServerName: acc.IMAPHost, MinVersion: tls.VersionTLS12})
	handshake, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err = secure.HandshakeContext(handshake); err != nil {
		stop()
		conn.Close()
		return nil, nil, err
	}
	client := imapclient.New(secure, opts)
	return client, func() { stop(); client.Close() }, nil
}

func (m *Manager) runWorker(ctx context.Context, acc Account, syncNow <-chan struct{}) {
	backoff := 2 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		err := m.runSession(ctx, &acc, syncNow)
		if time.Since(started) > 60*time.Second {
			backoff = 2 * time.Second
		}
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			log.Printf("[mail:%s] imap session error: %v (retrying in %s)", acc.EmailAddress, err, backoff)
			_, _ = m.db.Exec(ctx, `UPDATE mail_accounts SET last_error = $1 WHERE id = $2`, "mailbox synchronization failed", acc.ID)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
			backoff = min(backoff*2, time.Minute)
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

	c, closeClient, err := dial(ctx, *acc, opts)
	if err != nil {
		return err
	}
	defer closeClient()
	if err := c.Login(acc.Username, password).Wait(); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	selected, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		return fmt.Errorf("select INBOX: %w", err)
	}

	if err := m.selectMailbox(ctx, acc, selected); err != nil {
		return err
	}
	_, _ = m.db.Exec(ctx, `UPDATE mail_accounts SET last_error = '' WHERE id = $1`, acc.ID)
	if err := m.syncNewMessages(ctx, c, acc); err != nil {
		return err
	}

	// Enter IMAP IDLE loop (renews every 9 minutes per RFC 2177).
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

		renew := time.NewTimer(9 * time.Minute)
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
		if exitErr == nil {
			exitErr = idleCmd.Wait()
		}
		if exitErr != nil {
			return fmt.Errorf("idle close: %w", exitErr)
		}
		if err := m.syncNewMessages(ctx, c, acc); err != nil {
			return err
		}
	}
}

func (m *Manager) ingestMessage(ctx context.Context, acc *Account, uid int64, raw []byte, isRead, isStarred bool, activeRules []rules.Rule) error {
	sha, err := blob.Write(m.blobDir, raw)
	if err != nil {
		return err
	}

	mr, err := mail.CreateReader(bytes.NewReader(raw))
	if err != nil {
		return fmt.Errorf("%w: %v", errMalformed, err)
	}
	defer mr.Close()
	hdr := mr.Header
	auth := authenticationResults(hdr, *acc)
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
		toAddrs = []string{sdk.CleanUTF8(acc.EmailAddress)}
	}
	fromName = sdk.CleanUTF8(fromName)
	fromAddr = sdk.CleanUTF8(fromAddr)
	subject = sdk.CleanUTF8(subject)
	msgIDHdr = sdk.CleanUTF8(msgIDHdr)
	inReplyTo = sdk.CleanUTF8(inReplyTo)
	ccAddrs := extractAddrs(hdr, "Cc")

	var bodyPlain, rawHTML strings.Builder
	cidImages := make(map[string]string)
	var cidTotal int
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
			return fmt.Errorf("%w: %v", errMalformed, err)
		}
		cid := htmlsafe.NormalizeCID(p.Header.Get("Content-ID"))
		switch h := p.Header.(type) {
		case *mail.InlineHeader:
			ct, _, _ := h.ContentType()
			media, _, _ := mime.ParseMediaType(ct)
			media = strings.ToLower(strings.TrimSpace(media))
			data, err := io.ReadAll(io.LimitReader(p.Body, 5<<20))
			if err != nil {
				return fmt.Errorf("%w: %v", errMalformed, err)
			}
			if media == "text/html" {
				rawHTML.WriteString(sdk.CleanUTF8(string(data)))
			} else if media == "text/plain" {
				bodyPlain.Write(data)
			} else if cid != "" && len(data) <= 3<<20 && cidTotal < 10<<20 {
				if uri, ok := htmlsafe.SafeImageDataURI(media, data); ok {
					cidImages[cid] = uri
					cidTotal += len(data)
				}
			}
		case *mail.AttachmentHeader:
			fn, _ := h.Filename()
			ct, _, _ := h.ContentType()
			data, err := io.ReadAll(io.LimitReader(p.Body, 25<<20))
			if err != nil {
				return fmt.Errorf("%w: %v", errMalformed, err)
			}
			if cid != "" && len(data) <= 3<<20 && cidTotal < 10<<20 {
				if uri, ok := htmlsafe.SafeImageDataURI(ct, data); ok {
					cidImages[cid] = uri
					cidTotal += len(data)
				}
			}
			hash, err := blob.Write(m.blobDir, data)
			if err != nil {
				return err
			}
			attachments = append(attachments, attachRec{
				filename:    blob.Filename(fn),
				contentType: sdk.CleanUTF8(ct),
				size:        int64(len(data)),
				sha:         hash,
			})
		}
	}

	sanitizedHTML := htmlsafe.Sanitize(rawHTML.String(), cidImages)
	plain, snippet := messageText(bodyPlain.String(), sanitizedHTML)
	// Evaluate Tier-1 deterministic rules (non-AI rules run on ingest; AI/label rules run after enrichment).
	var ingestRules []rules.Rule
	for _, r := range activeRules {
		if !r.UsesAI() {
			ingestRules = append(ingestRules, r)
		}
	}
	outcome := rules.Evaluate(ingestRules, rules.MessageInput{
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
	backfill := uid <= acc.BackfillUntil
	tx, err := m.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		INSERT INTO mail_messages (
			id, account_id, folder, imap_uid, message_id_hdr, in_reply_to, thread_key,
			from_addr, from_name, to_addrs, to_addrs_text, cc_addrs,
			subject, snippet, body_plain, body_html,
			is_read, is_starred, is_archived, is_spam, labels, has_attachments, raw_blob_sha, received_at,uidvalidity,backfill,auth_spf,auth_dkim,auth_dmarc
		) VALUES (
			$1, $2, 'INBOX', $3, $4, $5, $6,
			$7, $8, $9, $10, $11,
			$12, $13, $14, $15,
			$16, $17, $18, $19, $20, $21, $22,$23,$24,$25,$26,$27,$28
		) ON CONFLICT (account_id, folder,uidvalidity, imap_uid) DO NOTHING
	`,
		id, acc.ID, uid, msgIDHdr, inReplyTo, threadKey,
		fromAddr, fromName, toAddrs, strings.Join(toAddrs, " "), ccAddrs,
		subject, snippet, plain, sanitizedHTML,
		isRead, isStarred, outcome.Archive, outcome.MarkSpam, labels, len(attachments) > 0, sha, date, acc.UIDValidity, backfill, auth.SPF, auth.DKIM, auth.DMARC,
	)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil // already synced
	}

	for _, att := range attachments {
		_, err = tx.Exec(ctx, `
			INSERT INTO mail_attachments (id, message_id, filename, content_type, size_bytes, blob_sha)
			VALUES ($1, $2, $3, $4, $5, $6)
		`, uuid.NewString(), id, att.filename, att.contentType, att.size, att.sha)
		if err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return err
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	if m.js != nil && !backfill {
		if !isRead && !outcome.SuppressPush && !outcome.MarkSpam && time.Since(date) < 10*time.Minute {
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
func (m *Manager) PushFlagUpdate(acc Account, uid int64, isRead *bool, isStarred *bool) error {
	if acc.SyncMode != "two_way" && acc.SyncMode != "two_way_keep_archive" {
		return nil
	}
	ctx, cancel := context.WithTimeout(m.rootCtx, 30*time.Second)
	defer cancel()
	if uid <= 0 || acc.UIDValidity == 0 {
		return nil
	}
	password, err := m.box.Decrypt(acc.PasswordEnc)
	if err != nil {
		return err
	}
	c, closeClient, err := dial(ctx, acc, nil)
	if err != nil {
		return err
	}
	defer closeClient()
	if err := c.Login(acc.Username, password).Wait(); err != nil {
		return err
	}
	selected, err := c.Select("INBOX", nil).Wait()
	if err != nil {
		return err
	}
	if int64(selected.UIDValidity) != acc.UIDValidity {
		return errors.New("mailbox UIDVALIDITY changed")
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

func extractAddrs(hdr mail.Header, key string) []string {
	list, err := hdr.AddressList(key)
	if err != nil {
		return []string{}
	}
	out := make([]string, 0, len(list))
	for _, a := range list {
		if a.Address != "" {
			out = append(out, sdk.CleanUTF8(a.Address))
		}
	}
	return out
}

// Only real HTML element names count as markup, so "<name@example.org>",
// "<https://…>" and "a < b" in plain text are left alone.
const htmlTags = `a|abbr|address|article|aside|b|bdi|bdo|big|blockquote|body|br|button|caption|center|cite|code|col|colgroup|dd|del|details|dfn|div|dl|dt|em|fieldset|figcaption|figure|font|footer|form|h[1-6]|head|header|hr|html|i|iframe|img|input|ins|kbd|label|legend|li|link|main|mark|meta|nav|noscript|object|ol|optgroup|option|p|picture|pre|q|s|samp|script|section|select|small|source|span|strike|strong|style|sub|summary|sup|svg|table|tbody|td|textarea|tfoot|th|thead|title|tr|tt|u|ul|var|video|wbr`

var (
	reTag = regexp.MustCompile(`(?i)</?(?:` + htmlTags + `)(?:\s[^<>]*)?/?>`)
	// Elements whose content is never shown, and comments.
	reHidden = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script\s*>|<style\b[^>]*>.*?</style\s*>|<head\b[^>]*>.*?</head\s*>|<title\b[^>]*>.*?</title\s*>|<!--.*?-->`)
	// A line ends at <br> and where blocks close; a line break written right behind it is the same one.
	reLineEnd    = regexp.MustCompile(`(?i)(?:<br\s*/?>|(?:</(?:p|div|tr|li|h[1-6]|blockquote|table|tbody|ul|ol|pre)\s*>[ \t]*)+)[ \t]*\r?\n?`)
	reCellEnd    = regexp.MustCompile(`(?i)</t[dh]\s*>`)
	reEntity     = regexp.MustCompile(`(?i)&(?:#x[0-9a-f]{1,6}|#[0-9]{1,7}|[a-z][a-z0-9]{1,30});`)
	reSpaces     = regexp.MustCompile(`[ \t\x{00a0}]+`)
	reLineEdges  = regexp.MustCompile(` ?\n ?`)
	reBlankLines = regexp.MustCompile(`\n{3,}`)
)

// unescape decodes character references. They must end in ";", so a query
// string such as "?a=1&copy=2" keeps its parameters.
func unescape(s string) string {
	return reEntity.ReplaceAllStringFunc(s, html.UnescapeString)
}

// markupText turns HTML into the text a reader would see, one line per block.
func markupText(s string) string {
	s = reHidden.ReplaceAllString(s, " ")
	s = reLineEnd.ReplaceAllString(s, "\n")
	s = reCellEnd.ReplaceAllString(s, " ")
	s = unescape(reTag.ReplaceAllString(s, ""))
	s = reSpaces.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), " ")
	s = reBlankLines.ReplaceAllString(reLineEdges.ReplaceAllString(s, "\n"), "\n\n")
	return strings.TrimSpace(s)
}

// messageText returns the readable text of a message and its one-line preview.
// htmlPart is the already sanitized HTML part, used when there is no plain part.
//
// Some senders put HTML into the text/plain part. That markup is removed, so
// neither the preview nor the plain view shows raw tags.
func messageText(plain, htmlPart string) (text, snippet string) {
	text = strings.TrimSpace(sdk.CleanUTF8(plain))
	switch {
	case text == "" && htmlPart != "":
		// Line breaks in HTML source are layout, not content.
		source := strings.Join(strings.Fields(htmlPart), " ")
		text = markupText(bluemonday.StrictPolicy().Sanitize(reCellEnd.ReplaceAllString(reLineEnd.ReplaceAllString(source, "\n"), " ")))
	case reTag.MatchString(text):
		text = markupText(text)
	}
	preview := strings.Join(strings.Fields(unescape(text)), " ")
	return text, sdk.TruncateRunes(preview, 180)
}
