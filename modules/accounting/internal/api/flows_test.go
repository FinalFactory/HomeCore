package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/einvoice"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	sdk "github.com/homecore/homecore/sdk/go"
)

func TestCorrectSettlement(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	b := base()
	b.Entity = a.id("select id from acc.entities where name='Stripe'")
	b.Fee = 3000
	before := a.post(b)
	b.Net = 8000
	b.Fee = 2500
	b.Reason = "Gebühr"
	_, e := ledger.CorrectBooking(ctx, a.DB, before.ID, "user", b)
	must(t, e)
	if a.id("select sum(net_cents)::text from acc.bookings where category_code='fee'") != "2500" {
		t.Fatal("original fee remains posted")
	}
}

func TestPostImportedDraft(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	id := uuid.NewString()
	raw := json.RawMessage(`{"id":"` + id + `","amount_cents":1350,"status":"booked","booking_date":"2026-01-03","original_currency":"USD","original_amount_cents":1500,"fx_rate":"0.90000000"}`)
	must(t, a.Bank(ctx, raw))
	must(t, audit.Run(ctx, a.DB))
	must(t, a.Bank(ctx, raw))
	b := base()
	b.ID = a.id("select id from acc.bookings where finance_tx_id=$1", id)
	b.Net = 1350
	out := a.post(b)
	if out.Currency != "USD" || out.Original != 1500 || out.Tx != id || out.FX == "" {
		t.Fatal(out)
	}
}

func TestDatedSwitchAndThresholds(t *testing.T) {
	a := setup(t)
	a.call("/settings", map[string]string{"founding_date": "2025-01-01"})
	b := base()
	b.Payment = "2025-12-22"
	b.Service = "2026-01-01"
	b.Recurring = true
	b.Net = tax.Prior
	first := a.post(b)
	if first.Year != 2026 || first.Payment != b.Payment || !first.Ten || first.Regime != tax.KU {
		t.Fatal(first)
	}
	b.Net = 100
	if a.post(b).VAT != 19 {
		t.Fatal("founding")
	}
	if a.post(base()).VAT != 1900 {
		t.Fatal("prior year")
	}
}

func TestAssistantAccess(t *testing.T) {
	a := setup(t)
	for _, path := range []string{"/state", "/pseudonyms/resolve", "/export/z3", "/ui/", "/reports", "/assistant/tools"} {
		if a.request(path, nil, "core.assistant", readScope).Code != 403 {
			t.Fatal(path)
		}
	}
	if a.request("/assistant/execute/propose_audit_findings", map[string]any{}, "core.assistant", readScope).Code != 403 {
		t.Fatal("wrong scope")
	}
	a.exec("update acc.settings set disclaimer_accepted_at=null")
	if a.request("/bookings", base(), "core", "").Code != 403 || strings.Contains(string(a.call("/state", nil)), "entities") {
		t.Fatal("gate")
	}
}

func TestIngestionAndMatching(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	tx, msg, att := uuid.NewString(), uuid.NewString(), uuid.NewString()
	day := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	invoice := einvoice.Invoice{Number: "R-2026-03", Regime: tax.Regular, Issue: day, Service: day, Due: day.AddDate(0, 0, 10), Seller: einvoice.Party{Name: "Vendor", Contact: "Contact", Street: "Hauptstraße 15", City: "Berlin", Country: "DE", Postcode: "10115", Email: "a@example.com", VAT: "DE123456789", IBAN: "DE89370400440532013000", Phone: "03012345678"}, Buyer: einvoice.Party{Name: "Company", Country: "DE", Street: "Markt 1", City: "Berlin", Postcode: "10115", Email: "b@example.com"}, Lines: []einvoice.Line{{Name: "Lizenz", Net: 10000, Rate: 19}}}
	_, pdf, _, err := einvoice.Generate(invoice)
	must(t, err)
	bank := map[string]any{"id": tx, "amount_cents": -11900, "status": "booked", "booking_date": "2026-01-02", "currency": "EUR"}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/internal/service-token" {
			var req struct {
				Scopes   []string
				ID       string `json:"module_id"`
				Audience string
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Scopes) != 1 || req.ID != "core.accounting" || r.Header.Get("Authorization") != "Bearer test" || !strings.HasPrefix(req.Scopes[0], strings.TrimPrefix(req.Audience, "core.")+":") {
				t.Error("bad token request")
				w.WriteHeader(403)
				return
			}
			write(w, map[string]string{"token": req.Scopes[0]})
			return
		}
		scope := r.Header.Get(sdk.HeaderModuleToken)
		switch r.URL.Path {
		case "/feed/transactions/" + tx:
			if scope != "finance:read_business_feed" {
				t.Error(scope)
			}
			write(w, bank)
		case "/feed/accounts":
			write(w, []string{})
		case "/feed/transactions":
			write(w, map[string]any{"transactions": []any{bank}})
		case "/messages/" + msg:
			if scope != "mail:read_body" {
				t.Error(scope)
			}
			write(w, map[string]any{"attachments": []any{map[string]string{"id": att, "filename": "Rechnung.pdf"}}})
		case "/messages/" + msg + "/attachments/" + att:
			if scope != "mail:read_attachments" {
				t.Error(scope)
			}
			w.Write(pdf)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer up.Close()
	a.Core, a.Finance, a.Mail, a.Secret = up.URL, up.URL, up.URL, "test"
	must(t, a.Sync(ctx, day))
	for _, event := range []struct {
		sub, src string
		data     any
	}{
		{sdk.SubjectFinanceTxBusinessFlagged, "core.finance", sdk.FinanceTxEvent{TransactionID: tx}},
		{sdk.SubjectMailReceived, "core.mail", sdk.MailReceivedEvent{MessageID: msg, HasAttach: true}},
		{sdk.SubjectMailEnriched, "core.llm-sorter", sdk.MailEnrichedEvent{MessageID: msg, Category: "invoice"}},
		{sdk.SubjectFinanceTxUpdated, "core.finance", sdk.FinanceTxEvent{TransactionID: tx}},
	} {
		raw, e := sdk.NewEnvelope(uuid.NewString(), event.sub, event.src, event.data)
		must(t, e)
		must(t, a.Handle(ctx, event.sub, raw))
	}
	if a.id("select count(*)::text from acc.bookings") != "1" || a.id("select invoice_number from acc.bookings where finance_tx_id=$1 and document_id is not null and gross_cents=11900", tx) != "R-2026-03" {
		t.Fatal("match")
	}
}
