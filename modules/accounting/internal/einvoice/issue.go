package einvoice

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Draft struct {
	Entity  string `json:"entity_id"`
	Service string `json:"service_date"`
	Due     string `json:"due_date"`
	Ref     string `json:"leitweg_id"`
	Lines   []Line `json:"lines"`
}

func (d Draft) Create(ctx context.Context, q db.Query) (string, error) {
	var id string
	if len(d.Lines) == 0 {
		return "", errors.New("no lines")
	}
	e := q.QueryRow(ctx, `insert into acc.outgoing_invoices(entity_id,service_date,due_date,leitweg_id,lines_json) values($1,$2,$3,$4,$5) returning id`, d.Entity, d.Service, d.Due, d.Ref, d.Lines).Scan(&id)
	return id, e
}

func Issue(ctx context.Context, p *pgxpool.Pool, v vault.Vault, id, actor string, cancel bool) (sdk.AccountingInvoiceEvent, error) {
	var event sdk.AccountingInvoiceEvent
	e := db.Serial(ctx, p, func(t pgx.Tx) error {
		var i Invoice
		var prefix string
		var originalSeller, originalBuyer Party
		if cancel {
			original := id
			if err := t.QueryRow(ctx, `update acc.outgoing_invoices set status='cancelled' where id=$1 and status in ('issued','paid') and cancels_invoice_id is null returning invoice_number,tax_regime_snapshot,seller_snapshot,buyer_snapshot`, original).Scan(&i.Cancel, &i.Regime, &originalSeller, &originalBuyer); err != nil {
				return err
			}
			if err := t.QueryRow(ctx, `insert into acc.outgoing_invoices(entity_id,service_date,due_date,leitweg_id,lines_json,cancels_invoice_id) select entity_id,service_date,current_date,leitweg_id,lines_json,id from acc.outgoing_invoices where id=$1 returning id`, original).Scan(&id); err != nil {
				return err
			}
		}
		a, b := &i.Seller, &i.Buyer
		a.Country = "DE"
		err := t.QueryRow(ctx, `select current_date,o.service_date,o.due_date,coalesce(o.leitweg_id,''),o.lines_json,s.invoice_prefix,
 s.business_name,s.owner_name,s.address,s.city,s.postcode,s.phone,s.email,s.ust_idnr,s.steuernummer,s.iban_business,
 e.name,e.kind,e.country,e.email,e.vat_id,coalesce(e.address_json->>'street',''),coalesce(e.address_json->>'city',''),coalesce(e.address_json->>'postcode','')
 from acc.outgoing_invoices o join acc.entities e on e.id=o.entity_id cross join acc.settings s where o.id=$1 and o.status='draft' for update of o`, id).Scan(&i.Issue, &i.Service, &i.Due, &i.Ref, &i.Lines, &prefix, &a.Name, &a.Contact, &a.Street, &a.City, &a.Postcode, &a.Phone, &a.Email, &a.VAT, &a.Tax, &a.IBAN, &b.Name, &b.Kind, &b.Country, &b.Email, &b.VAT, &b.Street, &b.City, &b.Postcode)
		if err != nil {
			return err
		}
		date := i.Service.Format(time.DateOnly)
		if cancel {
			i.Seller, i.Buyer = originalSeller, originalBuyer
		} else {
			var addition int64
			for _, l := range i.Lines {
				if l.Net <= 0 || l.Net > tax.MaxCents {
					return errors.New("invalid line")
				}
				if b.Country == "DE" {
					addition += l.Net
				}
			}
			i.Regime, _, err = ledger.Resolve(ctx, t, date, date, addition)
			if err != nil {
				return err
			}
		}
		var n int
		if err = t.QueryRow(ctx, "select count(*)+1 from acc.outgoing_invoices where invoice_number is not null and extract(year from issue_date)=$1", i.Issue.Year()).Scan(&n); err != nil {
			return err
		}
		i.Number = fmt.Sprintf("%s-%d-%04d", prefix, i.Issue.Year(), n)
		x, pdf, model, err := Generate(i)
		if err != nil {
			return err
		}
		docs := [2]string{}
		for j, data := range [][]byte{x, pdf} {
			name, mime, format := i.Number+".xml", "application/xml", "xrechnung_xml"
			if j == 1 {
				name, mime, format = i.Number+".pdf", "application/pdf", "zugferd_pdf"
			}
			path, h, err := v.Store(data, name, time.Now())
			if err != nil {
				return err
			}
			docs[j], _, err = v.Register(ctx, t, data, name, mime, format, "generated_invoice", "", path, h, model)
			if err != nil {
				return err
			}
		}
		gross := model.GrandTotal.Shift(2).IntPart()
		_, err = t.Exec(ctx, `update acc.outgoing_invoices set status='issued',invoice_number=$2,issue_date=$3,tax_regime_snapshot=$4,net_cents=$5,vat_cents=$6,gross_cents=$7,xrechnung_doc_id=$8,zugferd_doc_id=$9,seller_snapshot=$10,buyer_snapshot=$11 where id=$1`, id, i.Number, i.Issue, i.Regime, model.TaxBasisTotal.Shift(2).IntPart(), model.TaxTotal.Shift(2).IntPart(), gross, docs[0], docs[1], i.Seller, i.Buyer)
		if err != nil {
			return err
		}
		event = sdk.AccountingInvoiceEvent{InvoiceID: id, InvoiceNumber: i.Number, IssueDate: i.Issue.Format(time.DateOnly), AmountCents: gross, Currency: "EUR"}
		return db.Log(ctx, t, actor, "issue", "invoice", id, event)
	})
	return event, e
}
