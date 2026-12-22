package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type Service struct {
	DB                          *pgxpool.Pool
	Vault                       vault.Vault
	Core, Finance, Mail, Secret string
	JS                          nats.JetStreamContext
}

var client = &http.Client{Timeout: 25 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func request(ctx context.Context, u, header, token string, body any) ([]byte, error) {
	method := "GET"
	var data []byte
	if body != nil {
		method = "POST"
		var err error
		data, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	req, e := http.NewRequestWithContext(ctx, method, u, bytes.NewReader(data))
	if e != nil {
		return nil, e
	}
	req.Header.Set(header, token)
	req.Header.Set("Content-Type", "application/json")
	r, e := client.Do(req)
	if e != nil {
		return nil, e
	}
	defer r.Body.Close()
	if r.StatusCode == 403 {
		return nil, errPrivate
	}
	if r.StatusCode/100 != 2 {
		return nil, fmt.Errorf("upstream HTTP %d", r.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(r.Body, (16<<20)+1))
	if len(b) > 16<<20 {
		return nil, errors.New("response too large")
	}
	return b, e
}

var errPrivate = errors.New("upstream access denied")

func (s Service) call(ctx context.Context, scope, path string, body any) ([]byte, error) {
	base, audience := s.Mail, "core.mail"
	if strings.HasPrefix(scope, "finance:") {
		base, audience = s.Finance, "core.finance"
	}
	raw, e := request(ctx, s.Core+"/api/internal/service-token", "Authorization", "Bearer "+s.Secret, map[string]any{"module_id": "core.accounting", "audience": audience, "scopes": []string{scope}})
	if e != nil {
		return nil, fmt.Errorf("service token: %w", e)
	}
	var auth struct{ Token string }
	if json.Unmarshal(raw, &auth) != nil || auth.Token == "" {
		return nil, errors.New("missing token")
	}
	return request(ctx, base+path, sdk.HeaderModuleToken, auth.Token, body)
}

const feed = "finance:read_business_feed"

func (s Service) Sync(ctx context.Context, since time.Time) error {
	if _, e := s.call(ctx, feed, "/feed/accounts", nil); e != nil {
		return e
	}
	cursor := ""
	for {
		raw, e := s.call(ctx, feed, "/feed/transactions?since="+url.QueryEscape(since.Format(time.RFC3339))+"&cursor="+url.QueryEscape(cursor), nil)
		if e != nil {
			return e
		}
		var page struct {
			Items, Transactions []json.RawMessage
			Next                string `json:"next_cursor"`
		}
		if e = json.Unmarshal(raw, &page); e != nil {
			if e = json.Unmarshal(raw, &page.Items); e != nil {
				return e
			}
		}
		for _, item := range append(page.Items, page.Transactions...) {
			if e = s.Bank(ctx, item); e != nil {
				return e
			}
		}
		if page.Next == "" {
			break
		}
		if cursor == page.Next {
			return errors.New("repeated cursor")
		}
		cursor = page.Next
	}
	return audit.Run(ctx, s.DB)
}

func (s Service) MailAccounts(ctx context.Context) (json.RawMessage, error) {
	return s.call(ctx, "mail:read_list", "/accounts", nil)
}

func (s Service) Send(ctx context.Context, id, actor string) error {
	var number, account, email, x, p string
	e := s.DB.QueryRow(ctx, `select invoice_number,s.mail_account_id,o.buyer_snapshot->>'Email',xrechnung_doc_id,zugferd_doc_id from acc.outgoing_invoices o cross join acc.settings s where o.id=$1 and status='issued'`, id).Scan(&number, &account, &email, &x, &p)
	if e != nil {
		return e
	}
	var files []map[string]any
	for _, doc := range []string{x, p} {
		b, n, m, e := s.Vault.Fetch(ctx, s.DB, doc)
		if e != nil {
			return e
		}
		files = append(files, map[string]any{"filename": n, "content_type": m, "data_base64": b})
	}
	if _, e = s.call(ctx, "mail:send", "/send", map[string]any{"account_id": account, "to": []string{email}, "subject": "Rechnung " + number, "body_plain": "Anbei Ihre Rechnung " + number + ".", "attachments": files}); e != nil {
		return e
	}
	if _, e = s.DB.Exec(ctx, "update acc.outgoing_invoices set sent_via_mail_at=now() where id=$1", id); e != nil {
		return e
	}
	return db.Log(ctx, s.DB, actor, "send", "invoice", id, number)
}

func (s Service) Handle(ctx context.Context, subject string, data []byte) error {
	var env sdk.Envelope
	if json.Unmarshal(data, &env) != nil || env.Type != subject {
		return nil
	}
	switch subject {
	case sdk.SubjectFinanceTxBusinessFlagged, sdk.SubjectFinanceTxUpdated:
		var ev sdk.FinanceTxEvent
		if env.Source != "core.finance" || json.Unmarshal(env.Payload, &ev) != nil || uuid.Validate(ev.TransactionID) != nil {
			return nil
		}
		b, e := s.call(ctx, feed, "/feed/transactions/"+ev.TransactionID, nil)
		if e == errPrivate {
			return nil
		}
		if e != nil {
			return e
		}
		if e = s.Bank(ctx, b); e != nil {
			return e
		}
	case sdk.SubjectMailReceived, sdk.SubjectMailEnriched:
		var ev struct {
			ID       string `json:"message_id"`
			Category string
			Attach   bool `json:"has_attachments"`
		}
		if (env.Source != "core.mail" && env.Source != "core.llm-sorter") || json.Unmarshal(env.Payload, &ev) != nil || uuid.Validate(ev.ID) != nil || !ev.Attach && ev.Category != "invoice" {
			return nil
		}
		path := "/messages/" + ev.ID
		b, e := s.call(ctx, "mail:read_body", path, nil)
		if e != nil {
			return e
		}
		var msg struct {
			Attachments []struct{ ID, Filename string }
		}
		if e = json.Unmarshal(b, &msg); e != nil {
			return e
		}
		for _, a := range msg.Attachments {
			n := strings.ToLower(a.Filename)
			if !strings.HasSuffix(n, ".pdf") && !strings.HasSuffix(n, ".xml") || uuid.Validate(a.ID) != nil {
				continue
			}
			b, e = s.call(ctx, "mail:read_attachments", path+"/attachments/"+a.ID, nil)
			if e != nil {
				return e
			}
			if _, e = s.Document(ctx, b, a.Filename, ev.ID); e != nil {
				return e
			}
		}
	}
	return audit.Run(ctx, s.DB)
}

func (s Service) Subscribe(ctx context.Context) {
	for ctx.Err() == nil {
		sub, e := s.JS.PullSubscribe("", "accounting-ingest", nats.BindStream(sdk.StreamName), nats.ConsumerFilterSubjects(sdk.SubjectMailReceived, sdk.SubjectMailEnriched, sdk.SubjectFinanceTxUpdated, sdk.SubjectFinanceTxBusinessFlagged), nats.AckExplicit(), nats.AckWait(3*time.Minute), nats.MaxDeliver(10))
		if e != nil {
			log.Print(e)
			time.Sleep(3 * time.Second)
			continue
		}
		for ctx.Err() == nil {
			msgs, e := sub.Fetch(1, nats.MaxWait(2*time.Second))
			if e == nats.ErrTimeout {
				continue
			}
			if e != nil {
				break
			}
			for _, m := range msgs {
				if e = s.Handle(ctx, m.Subject, m.Data); e != nil {
					log.Printf("ingest %s: %v", m.Subject, e)
					_ = m.NakWithDelay(time.Minute)
				} else {
					_ = m.Ack()
				}
			}
		}
		_ = sub.Unsubscribe()
	}
}

func (s Service) Publish(subject string, payload any) {
	if s.JS == nil {
		return
	}
	data, e := sdk.NewEnvelope(uuid.NewString(), subject, "core.accounting", payload)
	if e == nil {
		_, e = s.JS.Publish(subject, data)
	}
	if e != nil {
		log.Printf("publish %s: %v", subject, e)
	}
}
