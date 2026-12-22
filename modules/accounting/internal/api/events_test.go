package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/einvoice"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

func TestJetStream(t *testing.T) {
	url := os.Getenv("ACCOUNTING_TEST_NATS")
	if url == "" {
		t.Skip("requires disposable JetStream")
	}
	a := setup(t)
	nc, e := nats.Connect(url)
	must(t, e)
	defer nc.Close()
	js, e := nc.JetStream()
	must(t, e)
	_, e = js.AddStream(&nats.StreamConfig{Name: sdk.StreamName, Subjects: []string{"finance.>", "mail.>"}, Storage: nats.MemoryStorage})
	must(t, e)
	defer js.DeleteStream(sdk.StreamName)
	id := uuid.NewString()
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/service-token" {
			write(w, map[string]string{"token": "test"})
			return
		}
		write(w, map[string]any{"id": id, "amount_cents": 100, "status": "booked", "booking_date": "2026-03-01"})
	}))
	defer mock.Close()
	ctx, cancel := context.WithCancel(context.Background())
	a.Core, a.Finance, a.JS = mock.URL, mock.URL, js
	done := make(chan struct{})
	go func() { defer close(done); a.Subscribe(ctx) }()
	defer func() { cancel(); <-done }()
	data, e := sdk.NewEnvelope(uuid.NewString(), sdk.SubjectFinanceTxUpdated, "core.finance", sdk.FinanceTxEvent{TransactionID: id})
	must(t, e)
	_, e = js.Publish(sdk.SubjectFinanceTxUpdated, data)
	must(t, e)
	for i := 0; i < 100; i++ {
		ci, e := js.ConsumerInfo(sdk.StreamName, "accounting-ingest")
		if e == nil && ci.AckFloor.Consumer == 1 && a.id("select count(*)::text from acc.bookings where finance_tx_id=$1", id) == "1" {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("no durable acknowledgement")
}

func TestAuditRules(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	id := a.id(`insert into acc.entities(pseudonym_code,kind,name,country,eu_member) values('VENDOR_0042','b2b_company','Cloud','US',false) returning id`)
	cust := a.id(`insert into acc.entities(pseudonym_code,kind,name,country,eu_member) values('CUSTOMER_0042','b2c_private','Privat','FR',true) returning id`)
	b := base()
	b.Net = tax.Current
	b.Fee = 1
	a.post(b)
	b.Entity = cust
	b.Fee = 0
	b.Net = tax.OSS
	a.post(b)
	b.Direction = "expense"
	b.Rate = 0
	b.Category = "equipment"
	b.Entity = id
	b.Number = "A"
	b.Recurring = true
	a.post(b)
	a.post(b)
	b.Category = "service"
	a.post(b)
	doc, e := a.Document(ctx, []byte("%PDF-1.7\nxx"), "test.pdf", "")
	must(t, e)
	a.exec("update acc.documents set parsed_einvoice_json='{}' where id=$1", doc)
	raw, _ := json.Marshal(map[string]any{"id": uuid.NewString(), "amount_cents": 100, "status": "booked", "booking_date": "2025-01-01"})
	must(t, a.Bank(ctx, raw))
	must(t, audit.Run(ctx, a.DB))
	must(t, audit.Run(ctx, a.DB))
	codes := a.id("select string_agg(distinct rule_code,',') from acc.audit_findings where status='open'")
	for _, code := range []string{"UNMATCHED_BANK_TX", "MISSING_RECEIPT", "KU_THRESHOLD_25K", "KU_THRESHOLD_100K", "TEN_DAY_RULE_CHECK", "REVERSE_CHARGE_13B_SUSPECT", "GWG_THRESHOLD_CHECK", "DUPLICATE_INVOICE", "EINVOICE_MISSING_FIELDS", "MOR_NET_BOOKING_SUSPECT", "OSS_THRESHOLD_10K"} {
		if !strings.Contains(codes, code) {
			t.Fatal(code, codes)
		}
	}
}

func TestConcurrentIssueAndMail(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	a.call("/settings", map[string]string{"business_name": "Muster", "owner_name": "Max Muster", "address": "Am Markt 1", "city": "Berlin", "postcode": "10115", "email": "a@example.com", "phone": "+49 30 12345678", "ust_idnr": "DE123456789", "iban_business": "DE89370400440532013000", "mail_account_id": "account"})
	var id string
	must(t, json.Unmarshal(a.call("/entities", map[string]any{"kind": "b2b_company", "name": "Company", "country": "DE", "email": "b@example.com", "address_json": map[string]string{"street": "Street 1", "city": "Berlin", "postcode": "10115"}}), &id))
	d := einvoice.Draft{Entity: id, Service: "2026-01-01", Due: "2026-12-31", Lines: []einvoice.Line{{Name: "Lizenz", Net: 10000, Rate: 19}}}
	broken := d
	broken.Lines = []einvoice.Line{{Name: "", Net: 123}}
	badID, e := broken.Create(ctx, a.DB)
	must(t, e)
	if _, e = einvoice.Issue(ctx, a.DB, a.Vault, badID, "user", false); e == nil {
		t.Fatal("broken draft issued")
	}
	results := make(chan error, 3)
	for range 3 {
		id, e := d.Create(ctx, a.DB)
		must(t, e)
		go func() { _, e := einvoice.Issue(ctx, a.DB, a.Vault, id, "user", false); results <- e }()
	}
	for range 3 {
		must(t, <-results)
	}
	if a.id("select string_agg(right(invoice_number,4),',' order by invoice_number) from acc.outgoing_invoices") != "0001,0002,0003" {
		t.Fatal("gap")
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/service-token" {
			write(w, map[string]string{"token": "mail:send"})
			return
		}
		var msg struct {
			Attachments []struct {
				Data []byte `json:"data_base64"`
			}
			To []string
		}
		if r.URL.Path != "/send" || r.Header.Get(sdk.HeaderModuleToken) != "mail:send" || json.NewDecoder(r.Body).Decode(&msg) != nil || len(msg.Attachments) != 2 || msg.To[0] != "b@example.com" {
			t.Error("wrong mail payload")
		}
		for _, file := range msg.Attachments {
			if _, e := einvoice.Parse(file.Data); e != nil {
				t.Error(e)
			}
		}
		write(w, true)
	}))
	defer up.Close()
	a.Core, a.Mail, a.Secret = up.URL, up.URL, "test"
	must(t, a.Send(ctx, a.id("select id from acc.outgoing_invoices where status='issued' limit 1"), "user"))
}
