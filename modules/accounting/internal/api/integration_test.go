package api

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/einvoice"
	"github.com/homecore/homecore/modules/accounting/internal/ingest"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5/pgxpool"
)

type app struct {
	Server
	handler http.Handler
	key     ed25519.PrivateKey
	t       *testing.T
}

func must(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func setup(t *testing.T) *app {
	ctx := context.Background()
	u := os.Getenv("ACCOUNTING_TEST_URL")
	if u == "" {
		t.Skip("set ACCOUNTING_TEST_URL for isolated PostgreSQL tests")
	}
	admin, e := pgxpool.New(ctx, u)
	must(t, e)
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, e = admin.Exec(ctx, "create database "+name)
	must(t, e)
	t.Cleanup(func() { _, e := admin.Exec(ctx, "drop database "+name); admin.Close(); must(t, e) })
	cfg := admin.Config()
	cfg.ConnConfig.Database = name
	p, e := pgxpool.NewWithConfig(ctx, cfg)
	must(t, e)
	t.Cleanup(p.Close)
	_, e = p.Exec(ctx, db.Migration)
	must(t, e)
	_, e = p.Exec(ctx, db.Migration)
	must(t, e)
	pub, key, e := ed25519.GenerateKey(nil)
	must(t, e)
	s := Server{ingest.Service{DB: p, Vault: vault.Vault(t.TempDir())}}
	app := &app{s, s.Routes(sdk.NewStaticKeyProvider(pub)), key, t}
	app.call("/acknowledge", map[string]string{})
	return app
}

func (a *app) request(path string, body any, caller, scope string) *httptest.ResponseRecorder {
	a.t.Helper()
	data, e := json.Marshal(body)
	must(a.t, e)
	method := "POST"
	if body == nil {
		method = "GET"
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	token, e := sdk.IssueModuleTokenEd25519(a.key, sdk.ModuleClaims{ModuleID: caller, Audience: "core.accounting", Role: "admin", Subject: "user", API: []string{scope}})
	must(a.t, e)
	r.Header.Set(sdk.HeaderModuleToken, token)
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	return w
}

func (a *app) call(path string, body any) []byte {
	a.t.Helper()
	w := a.request(path, body, "core", "")
	if w.Code != 200 {
		a.t.Fatalf("%s HTTP %d: %s", path, w.Code, w.Body)
	}
	return w.Body.Bytes()
}

func (a *app) post(b ledger.Booking) ledger.Booking {
	a.t.Helper()
	var out ledger.Booking
	must(a.t, json.Unmarshal(a.call("/bookings", b), &out))
	return out
}

func (a *app) exec(sql string, args ...any) {
	a.t.Helper()
	_, e := a.DB.Exec(context.Background(), sql, args...)
	must(a.t, e)
}

func (a *app) id(sql string, args ...any) string {
	a.t.Helper()
	var id string
	must(a.t, a.DB.QueryRow(context.Background(), sql, args...).Scan(&id))
	return id
}

func base() ledger.Booking {
	return ledger.Booking{Amounts: tax.Amounts{Net: 10000}, Direction: "income", Payment: "2026-01-01", Rate: 19, Description: "Lizenz"}
}

func TestManifest(t *testing.T) {
	m, e := sdk.LoadManifest("../../module.yaml")
	must(t, e)
	if m.ID != "core.accounting" || m.Runtime.Port != 8086 {
		t.Fatal(m)
	}
}

func TestStornoAndIntegrity(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	id, e := a.Document(ctx, []byte("%PDF-1.7\nABC"), "../test.pdf", "")
	must(t, e)
	b := base()
	b.Doc = id
	b = a.post(b)
	old := b.ID
	for _, stmt := range []string{"update acc.bookings set net_cents=0 where entry_type='posted'", "delete from acc.bookings where entry_type='posted'", "delete from acc.documents", "update acc.audit_log set actor='evil'", "delete from acc.audit_log", "update acc.documents set original_filename='renamed'", "update acc.documents set sha256=repeat('0',64)", "update acc.documents set archived_at=now()", "update acc.documents set vault_rel_path='x'", "update acc.documents set format='x'", "update acc.documents set mime_type='x'", "update acc.documents set size_bytes=0"} {
		if _, e = a.DB.Exec(ctx, stmt); e == nil || !strings.Contains(e.Error(), "GoBD violation") {
			t.Fatal(stmt, e)
		}
	}
	b.Net = 11111
	b.Reason = "Korrektur"
	invalid := b
	invalid.Net = -1
	if _, e = ledger.CorrectBooking(ctx, a.DB, old, "user", invalid); e == nil {
		t.Fatal("invalid correction")
	}
	b, e = ledger.CorrectBooking(ctx, a.DB, old, "user", b)
	must(t, e)
	if b.Supersedes != old || a.id("select sum(net_cents)::text from acc.bookings where entry_type<>'draft'") != "11111" || a.id("select count(*)::text from acc.audit_log where action='correct'") != "1" {
		t.Fatal(b)
	}
	for _, key := range []string{"2026-01", "2026-Q1", "2026"} {
		must(t, ledger.Lock(ctx, a.DB, a.Vault, key, "tester"))
	}
	_, e = ledger.Verify(ctx, a.DB, a.Vault)
	must(t, e)
	if a.request("/bookings", base(), "core", "").Code == 200 {
		t.Fatal("locked")
	}
	file := filepath.Join(string(a.Vault), a.id("select vault_rel_path from acc.documents"))
	st, e := os.Stat(file)
	must(t, e)
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0444 {
		t.Fatal(st.Mode())
	}
	must(t, os.Chmod(file, 0600))
	must(t, os.WriteFile(file, []byte("%PDF-1.7\nABD"), 0600))
	if _, e = ledger.Verify(ctx, a.DB, a.Vault); e == nil {
		t.Fatal("one-byte change not detected")
	}
}

func TestRegimeAndReports(t *testing.T) {
	a := setup(t)
	b := base()
	old := a.post(b)
	a.call("/regimes", map[string]string{"effective_from": "2026-03-01", "regime": tax.Regular, "taxation_method": "soll", "ustva_frequency": "monthly"})
	b.Invoice = "2026-03-01"
	newer := a.post(b)
	if newer.VAT != 1900 || newer.USt != "81" || old.VAT != 0 || a.id("select tax_regime_snapshot from acc.bookings where id=$1", old.ID) != tax.KU {
		t.Fatal(newer)
	}
	b.Rate = 7
	if a.post(b).USt != "86" {
		t.Fatal("7%")
	}
	b.Direction = "expense"
	if a.post(b).Input != 700 {
		t.Fatal("input VAT")
	}
	b.Category = "service"
	b.Entity = a.id("select id from acc.entities where name='Unity'")
	if a.post(b).Input != 1900 {
		t.Fatal("13b")
	}
	result := string(a.call("/reports?year=2026", nil))
	for _, k := range []string{"81", "86", "66", "46", "47", "67", "83"} {
		if !strings.Contains(result, `"Code":"`+k+`"`) {
			t.Fatal(result)
		}
	}
	a.call("/state", nil)
	a.call("/widget", nil)
	a.call("/search?q=Lizenz", nil)
}

func TestBreach(t *testing.T) {
	a := setup(t)
	b := base()
	b.Net = tax.Current
	if a.post(b).VAT != 0 {
		t.Fatal("boundary")
	}
	b.Net = 100
	if a.post(b).VAT != 19 {
		t.Fatal("cutoff")
	}
}

func TestMoRAndAssets(t *testing.T) {
	a := setup(t)
	b := base()
	b.Entity = a.id("select id from acc.entities where name='Stripe'")
	b.Fee = 3000
	if a.post(b).Net != 13000 || a.id("select net_cents::text from acc.bookings where category_code='fee'") != "3000" {
		t.Fatal("gross/fee")
	}
	for name, rule := range map[string]string{"Steam": "ust_0_export", "Unity": "eu_b2b_rc_out"} {
		b.Entity = a.id("select id from acc.entities where name=$1", name)
		got := a.post(b)
		if got.Rule != rule || got.Net != 10000 {
			t.Fatal(got)
		}
	}
	b = base()
	b.Direction = "expense"
	b.Category = "equipment"
	b.Net = 80000
	posted := a.post(b)
	a.call("/assets", tax.Asset{Name: "Computer", Method: "gwg_instant", ID: posted.ID})
	if a.id("select depreciable_cents::text from acc.assets") != "95200" {
		t.Fatal("gross GWG")
	}
	b.Net++
	posted = a.post(b)
	if a.request("/assets", tax.Asset{Name: "Computer", Method: "gwg_instant", ID: posted.ID}, "core", "").Code == 200 {
		t.Fatal("above GWG")
	}
}

func TestAssistant(t *testing.T) {
	a := setup(t)
	a.exec(`update acc.settings set business_name='Muster GmbH',owner_name='Max Mustermann',address='Bergstraße 15',steuernummer='12/345/67890',iban_business='DE89370400440532013000'`)
	id := a.id(`insert into acc.entities(pseudonym_code,kind,name,country,eu_member,vat_id,email,address_json) values('CUSTOMER_10841','b2b_company','Jörg Müller','IE',true,'IE1234567A','test@example.com','{"street":"Hauptstraße 23"}') returning id`)
	pii := []string{"Muster GmbH", "Max Mustermann", "Bergstraße 15", "12/345/67890", "DE89370400440532013000", "Jörg Müller", "IE1234567A", "test@example.com", "Hauptstraße 23", "+49 30 12345678", "COBADEFFXXX", "DE123456789"}
	b := base()
	b.Description = strings.Join(pii, " ")
	b.Entity = id
	b = a.post(b)
	tx := map[string]any{"id": uuid.NewString(), "amount_cents": 1200, "purpose": b.Description, "status": "booked", "booking_date": "2026-03-02"}
	raw, _ := json.Marshal(tx)
	must(t, a.Bank(context.Background(), raw))
	must(t, audit.Run(context.Background(), a.DB))
	a.call("/assistant/tools", nil)
	for _, tool := range catalog {
		args := map[string]any{}
		switch tool.name {
		case "get_tax_summary":
			args["year"] = 2026
		case "inspect_booking":
			args["booking_id"] = b.ID
		case "get_audit_bundle":
			args["period"] = "2026"
			args["include_drafts"] = true
		case "propose_audit_findings":
			args["title"] = b.Description
			args["booking_id"] = b.ID
		}
		req := map[string]any{"tool_name": "accounting." + tool.name, "user_id": "user", "arguments": args}
		var first, second map[string]any
		for _, stage := range []string{"preview", "execute"} {
			caller := "core"
			dst := &first
			if stage == "execute" {
				req["consent_id"] = "approved"
				caller = "core.assistant"
				dst = &second
			}
			w := a.request("/assistant/"+stage+"/"+tool.name, req, caller, tool.scope)
			if w.Code != 200 {
				t.Fatal(tool.name, w.Code, w.Body)
			}
			for _, s := range pii {
				if strings.Contains(strings.ToLower(w.Body.String()), strings.ToLower(s)) {
					t.Fatal("PII", s)
				}
			}
			must(t, json.Unmarshal(w.Body.Bytes(), dst))
		}
		if !reflect.DeepEqual(first["preview_payload"], second["result"]) {
			t.Fatal(tool.name, first, second)
		}
	}
	if a.id("select count(*)::text from acc.audit_findings where source='ai_chat'") != "1" || a.id("select count(*)::text from acc.bookings") != "2" {
		t.Fatal("advisory side effects")
	}
	if a.request("/pseudonyms/resolve", nil, "core.assistant", "*").Code != 403 {
		t.Fatal("service access")
	}
	if !strings.Contains(string(a.call("/pseudonyms/resolve", nil)), "Jörg Müller") {
		t.Fatal("mapping")
	}
}

func TestIssueAndZ3(t *testing.T) {
	a := setup(t)
	ctx := context.Background()
	a.exec(`update acc.settings set business_name='Muster',owner_name='Max Muster',address='Bergstraße 15',city='Berlin',postcode='10115',email='a@example.com',phone='+49 30 12345678',steuernummer='12/345/67890',iban_business='DE89370400440532013000'`)
	entity := a.id(`insert into acc.entities(pseudonym_code,kind,name,country,eu_member,email,address_json) values('CUSTOMER_10841','b2b_company','Jörg Müller','DE',true,'test@example.com','{"street":"Hauptstraße 23","postcode":"10115","city":"Berlin"}') returning id`)
	d := einvoice.Draft{Entity: entity, Service: "2026-01-01", Due: "2026-12-31", Lines: []einvoice.Line{{Name: "Lizenz", Net: 10000, Rate: 19}}}
	id, e := d.Create(ctx, a.DB)
	must(t, e)
	if a.id("select status from acc.outgoing_invoices where invoice_number is null") != "draft" {
		t.Fatal("draft")
	}
	event, e := einvoice.Issue(ctx, a.DB, a.Vault, id, "user", false)
	must(t, e)
	if !strings.HasSuffix(event.InvoiceNumber, "-0001") {
		t.Fatal(event)
	}
	if _, e = einvoice.Issue(ctx, a.DB, a.Vault, id, "user", false); e == nil {
		t.Fatal("duplicate issue")
	}
	if _, err := a.DB.Exec(ctx, "delete from acc.outgoing_invoices where id=$1", id); err == nil {
		t.Fatal("issued invoice deleted")
	}
	a.exec("update acc.entities set name='Changed after issue',country='IE' where id=$1", entity)
	cancel, e := einvoice.Issue(ctx, a.DB, a.Vault, id, "user", true)
	must(t, e)
	if !strings.HasSuffix(cancel.InvoiceNumber, "-0002") {
		t.Fatal(cancel)
	}
	creditXML, _, _, e := a.Vault.Fetch(ctx, a.DB, a.id("select xrechnung_doc_id from acc.outgoing_invoices where id=$1", cancel.InvoiceID))
	must(t, e)
	credit, e := einvoice.Parse(creditXML)
	must(t, e)
	if credit.Buyer.Name != "Jörg Müller" || len(credit.InvoiceReferencedDocument) != 1 || credit.InvoiceReferencedDocument[0].ID != event.InvoiceNumber {
		t.Fatal("credit note snapshot")
	}
	for _, key := range []string{"xrechnung_doc_id", "zugferd_doc_id"} {
		doc := a.id("select "+key+" from acc.outgoing_invoices where id=$1", id)
		b, _, _, e := a.Vault.Fetch(ctx, a.DB, doc)
		must(t, e)
		if vault.Hash(b) != a.id("select sha256 from acc.documents where id=$1", doc) {
			t.Fatal("raw")
		}
		parsed, e := einvoice.Parse(b)
		must(t, e)
		if parsed.InvoiceNumber != event.InvoiceNumber {
			t.Fatal("roundtrip")
		}
	}
	raw := []byte("%PDF-1.7\nraw;bytes")
	doc, e := a.Document(ctx, raw, "input.pdf", "")
	must(t, e)
	b := base()
	b.Doc = doc
	b.Payment = event.IssueDate
	if time.Now().Year() != 2026 {
		b.Payment = "2026-01-01"
	}
	a.post(b)
	w := a.request("/export/z3?year=2026", nil, "core", "")
	if w.Code != 200 || w.Header().Get("X-HomeCore-Z3-SHA256") != vault.Hash(w.Body.Bytes()) {
		t.Fatal(w.Code, w.Body.String())
	}
	z, e := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	must(t, e)
	files := map[string][]byte{}
	for _, f := range z.File {
		r, e := f.Open()
		must(t, e)
		files[f.Name], e = io.ReadAll(r)
		must(t, e)
		r.Close()
	}
	for _, n := range []string{"index.xml", "gdpdu-01-08-2002.dtd", "README.txt", "Verfahrensdokumentation.md", "journal.csv", "accounts.csv", "entities.csv", "documents.csv", "assets.csv", "tax_regimes.csv"} {
		if len(files[n]) == 0 {
			t.Fatal(n)
		}
		if strings.HasSuffix(n, ".csv") {
			r := csv.NewReader(bytes.NewReader(files[n]))
			r.Comma = ';'
			all, e := r.ReadAll()
			must(t, e)
			if n == "documents.csv" {
				for _, row := range all[1:] {
					if vault.Hash(files[row[4]]) != row[3] {
						t.Fatal(row)
					}
				}
			}
			if n == "journal.csv" && (!strings.Contains(string(files[n]), strings.ReplaceAll(b.Payment, "-", "")) || !strings.Contains(string(files[n]), "100,00")) {
				t.Fatal(string(files[n]))
			}
		}
	}
	dir := t.TempDir()
	for _, name := range []string{"index.xml", "gdpdu-01-08-2002.dtd"} {
		must(t, os.WriteFile(filepath.Join(dir, name), files[name], 0600))
	}
	if bin, e := exec.LookPath("xmllint"); e == nil {
		cmd := exec.Command(bin, "--nonet", "--noout", "--valid", "index.xml")
		cmd.Dir = dir
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	} else {
		t.Log("xmllint unavailable, DTD validation omitted")
	}
}
