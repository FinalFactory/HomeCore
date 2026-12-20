package imapworker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/homecore/homecore/modules/mail/internal/db"
	"github.com/homecore/homecore/modules/mail/internal/testdb"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

func TestReconcileWorkerLifetime(t *testing.T) {
	pool := testdb.Pool(t)
	root, stop := context.WithCancel(context.Background())
	defer stop()
	m := NewManager(root, pool, nil, nil, t.TempDir())
	defer m.StopAll()
	started := make(chan context.Context, 1)
	m.run = func(ctx context.Context, _ Account, _ <-chan struct{}) { started <- ctx; <-ctx.Done() }
	query, cancel := context.WithCancel(root)
	defer cancel()
	if err := m.Reconcile(query); err != nil {
		t.Fatal(err)
	}
	cancel()
	worker := <-started
	if m.TriggerAll() != 1 || len(m.trigger["a"]) != 1 {
		t.Fatal("enabled worker did not receive sync")
	}
	if m.TriggerAll() != 1 || len(m.trigger["a"]) != 1 {
		t.Fatal("duplicate sync was not coalesced")
	}
	if err := m.Reconcile(query); err == nil {
		t.Fatal("expected cancelled query")
	}
	if worker.Err() != nil {
		t.Fatal("request cancelled worker")
	}
	stop()
	select {
	case <-worker.Done():
	case <-time.After(time.Second):
		t.Fatal("root did not stop worker")
	}
}

func TestUIDCursor(t *testing.T) {
	if n := contiguous(2, []imap.UID{4, 5, 7}, map[imap.UID]bool{4: true, 7: true}); n != 4 {
		t.Fatal(n)
	}
}

func TestMessageText(t *testing.T) {
	for _, tc := range []struct{ name, plain, html, text, snippet string }{
		{
			name:    "markup in a text/plain part",
			plain:   "Test --<br><strong>Acme Workshop</strong> - Support<br>\r\n<small style=\"color:#888\">Sent &amp; signed&nbsp;by Tom&#39;s desk</small><style>small{color:red}</style><!-- sig -->",
			text:    "Test --\nAcme Workshop - Support\nSent & signed by Tom's desk",
			snippet: "Test -- Acme Workshop - Support Sent & signed by Tom's desk",
		},
		{
			name:    "addresses, links and comparisons are not tags",
			plain:   "Write to Ada <ada@example.org>\r\n  or see <https://example.org/a?b=1&copy=2> if a < b",
			text:    "Write to Ada <ada@example.org>\r\n  or see <https://example.org/a?b=1&copy=2> if a < b",
			snippet: "Write to Ada <ada@example.org> or see <https://example.org/a?b=1&copy=2> if a < b",
		},
		{
			name:    "entities in a preview without tags",
			plain:   "Fish &amp; chips\n\n&euro;5&nbsp;each &#8211; today",
			text:    "Fish &amp; chips\n\n&euro;5&nbsp;each &#8211; today",
			snippet: "Fish & chips €5 each – today",
		},
		{
			name:    "text from the HTML part",
			html:    "<p>Hello &amp;\n   welcome</p>\n<table><tr><td>Tom&#39;s</td><td><b>or</b>der</td></tr></table><div>Bye&nbsp;now</div>",
			text:    "Hello & welcome\nTom's order\nBye now",
			snippet: "Hello & welcome Tom's order Bye now",
		},
		{
			name:    "plain text wins over the HTML part",
			plain:   " Plain\n",
			html:    "<p>Rich</p>",
			text:    "Plain",
			snippet: "Plain",
		},
		{
			name:    "long previews are cut after 180 characters",
			plain:   strings.Repeat("x", 179) + "<b>äö</b>",
			text:    strings.Repeat("x", 179) + "äö",
			snippet: strings.Repeat("x", 179) + "ä…",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text, snippet := messageText(tc.plain, tc.html)
			if text != tc.text || snippet != tc.snippet {
				t.Fatalf("text %q, snippet %q", text, snippet)
			}
		})
	}
}

func TestMailbox(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := context.Background()
	m := NewManager(ctx, pool, nil, nil, t.TempDir())
	defer m.StopAll()
	a := Account{ID: "a", Provider: "gmail"}
	t.Setenv("MAIL_INITIAL_SYNC_DAYS", "7")
	for range 2 {
		if err := m.selectMailbox(ctx, &a, &imap.SelectData{UIDValidity: 7, UIDNext: 15}); err != nil {
			t.Fatal(err)
		}
		if a.InitialSince == nil || time.Since(*a.InitialSince) < 7*24*time.Hour || time.Since(*a.InitialSince) > 8*24*time.Hour || a.BackfillUntil != 14 {
			t.Fatal(a)
		}
	}
	raw := "Authentication-Results: mx.google.com.evil; spf=fail\r\nAuthentication-Results: mx.google.com; spf=pass; dkim=pass; dmarc=fail\r\nAuthentication-Results: mx.google.com; spf=fail\r\nFrom: test@example.org\r\nSubject: Grüße\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + strings.Repeat("x", 179) + "äö\x00\xff"
	for range 2 {
		if err := m.ingestMessage(ctx, &a, 4, []byte(raw), false, false, nil); err != nil {
			t.Fatal(err)
		}
	}
	var id, snippet, spf, dkim, dmarc string
	var pending bool
	if err := pool.QueryRow(ctx, "SELECT id,snippet,auth_spf,auth_dkim,auth_dmarc,backfill AND published_at IS NULL FROM mail_messages").Scan(&id, &snippet, &spf, &dkim, &dmarc, &pending); err != nil || !pending || !strings.HasSuffix(snippet, "ä…") || spf != "pass" || dkim != "pass" || dmarc != "fail" {
		t.Fatal(err, snippet, spf, dkim, dmarc, pending)
	}
	for _, src := range []string{"untrusted", "core.llm-sorter", "core.llm-sorter"} {
		env, _ := sdk.NewEnvelope("id", sdk.SubjectMailEnriched, src, sdk.MailEnrichedEvent{MessageID: id, Category: "other", Labels: []string{"parcel"}, PossiblePromptInjection: true, Extracted: json.RawMessage(`{"carrier":"DHL"}`)})
		err := m.applyEnrichment(ctx, sdk.SubjectMailEnriched, env)
		if (src == "untrusted" && !errors.Is(err, errInvalidEvent)) || (src != "untrusted" && err != nil) {
			t.Fatal(src, err)
		}
	}
	var ok bool
	if err := pool.QueryRow(ctx, `SELECT possible_prompt_injection AND labels=ARRAY['needs-review'] AND llm_labels=ARRAY['parcel'] AND llm_extracted->>'carrier'='DHL' FROM mail_messages WHERE id=$1`, id).Scan(&ok); err != nil || !ok {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		if err := m.recordFailure(ctx, &a, 6, errMalformed); (err == nil) != (i == 3) {
			t.Fatal(i, err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE mail_accounts SET last_uid=12"); err != nil {
		t.Fatal(err)
	}
	if err := m.selectMailbox(ctx, &a, &imap.SelectData{UIDValidity: 8, UIDNext: 5}); err != nil || a.LastUID != 0 {
		t.Fatal(a, err)
	}
	if err := m.ingestMessage(ctx, &a, 4, []byte(raw), false, false, nil); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM mail_messages").Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

func TestCredentialMigration(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := context.Background()
	key := make([]byte, 32)
	old, _ := crypto.NewBox(key)
	current, _ := crypto.NewBox(sdk.DeriveSubkey(key, "mail-credentials"))
	value, _ := old.Encrypt("test-password")
	if _, err := pool.Exec(ctx, "UPDATE mail_accounts SET password_enc=$1", value); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := db.MigrateCredentials(ctx, pool, old, current); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, "SELECT password_enc FROM mail_accounts").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if pw, err := current.Decrypt(value); err != nil || pw != "test-password" {
		t.Fatal("failed to rewrap")
	}
}

func TestJetStreamOutboxAndEnrichment(t *testing.T) {
	url := os.Getenv("HOMECORE_TEST_NATS_URL")
	if url == "" {
		t.Skip("requires isolated empty JetStream server")
	}
	pool := testdb.Pool(t)
	ctx := context.Background()
	nc, err := nats.Connect(url)
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	js, err := nc.JetStream()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = js.StreamInfo(sdk.StreamName); !errors.Is(err, nats.ErrStreamNotFound) {
		t.Fatal("requires empty JetStream server", err)
	}
	m := NewManager(ctx, pool, nil, nil, t.TempDir())
	defer m.StopAll()
	a := Account{ID: "a", UIDValidity: 1, BackfillUntil: 5}
	if err = m.ingestMessage(ctx, &a, 1, []byte("Subject: hello\r\n\r\nbody"), false, false, nil); err != nil {
		t.Fatal(err)
	}
	m.js = js
	if _, err = m.publishPending(ctx); err == nil {
		t.Fatal("unexpected success without stream")
	}
	if _, err = js.AddStream(&nats.StreamConfig{Name: sdk.StreamName, Subjects: []string{"mail.>"}}); err != nil {
		t.Fatal(err)
	}
	defer js.DeleteStream(sdk.StreamName)
	if n, err := m.publishPending(ctx); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	msg, err := js.GetLastMsg(sdk.StreamName, sdk.SubjectMailReceived)
	if err != nil {
		t.Fatal(err)
	}
	var env sdk.Envelope
	var e sdk.MailReceivedEvent
	if json.Unmarshal(msg.Data, &env) != nil || json.Unmarshal(env.Payload, &e) != nil || !e.Backfill || msg.Header.Get(nats.MsgIdHdr) != e.MessageID {
		t.Fatal(env)
	}
	worker := NewManager(ctx, pool, nil, js, t.TempDir())
	defer worker.StopAll()
	for _, subject := range []string{sdk.SubjectMailEnriched, sdk.SubjectMailSuspicious} {
		raw, _ := sdk.NewEnvelope(uuid.NewString(), subject, "core.llm-sorter", sdk.MailEnrichedEvent{MessageID: e.MessageID, Model: "test", Category: "other"})
		if _, err = js.Publish(subject, raw); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		info, err := js.ConsumerInfo(sdk.StreamName, "mail-enrichment")
		if err == nil && info.AckFloor.Consumer == 2 {
			var valid bool
			if err := pool.QueryRow(ctx, "SELECT possible_prompt_injection AND llm_model='test' AND published_at IS NOT NULL FROM mail_messages").Scan(&valid); err != nil || !valid {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("enrichment not acknowledged")
}

func TestStreamingSearchAndFetch(t *testing.T) {
	pool := testdb.Pool(t)
	ctx := context.Background()
	m := NewManager(ctx, pool, nil, nil, t.TempDir())
	defer m.StopAll()
	a := Account{ID: "a"}
	if err := m.selectMailbox(ctx, &a, &imap.SelectData{UIDValidity: 7, UIDNext: 52}); err != nil {
		t.Fatal(err)
	}
	wire, server := net.Pipe()
	defer server.Close()
	server.SetDeadline(time.Now().Add(10 * time.Second))
	finished := make(chan error, 1)
	go func() {
		defer server.Close()
		fmt.Fprint(server, "* OK [CAPABILITY IMAP4rev1] hello\r\n")
		reader := bufio.NewReader(server)
		for i, want := range []string{"UID SEARCH", "UID FETCH 1:50 ", "UID FETCH 51 ", "UID SEARCH UID 52:*"} {
			line, err := reader.ReadString('\n')
			if err != nil || !strings.Contains(line, want) || (i == 0 && !strings.Contains(line, "SINCE")) {
				finished <- fmt.Errorf("expected %s, got %q (%v)", want, line, err)
				return
			}
			tag, _, _ := strings.Cut(line, " ")
			switch i {
			case 0:
				fmt.Fprint(server, "* SEARCH")
				for uid := 1; uid <= 51; uid++ {
					fmt.Fprintf(server, " %d", uid)
				}
				fmt.Fprint(server, "\r\n")
			case 1, 2:
				body := "Subject: test\r\n\r\ntext"
				for uid := min(i*50, 51); uid > (i-1)*50; uid-- {
					fmt.Fprintf(server, "* %d FETCH (UID %d FLAGS () BODY[] {%d}\r\n%s)\r\n", uid, uid, len(body), body)
				}
			case 3:
				fmt.Fprint(server, "* SEARCH 51\r\n")
			}
			fmt.Fprintf(server, "%s OK done\r\n", tag)
		}
		finished <- nil
	}()
	c := imapclient.New(wire, nil)
	defer c.Close()
	for range 2 {
		if err := m.syncNewMessages(ctx, c, &a); err != nil {
			t.Fatal(err, <-finished)
		}
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT COUNT(*) FROM mail_messages WHERE backfill").Scan(&count); err != nil || count != 51 || a.LastUID != 51 {
		t.Fatal(err, count, a)
	}
}
