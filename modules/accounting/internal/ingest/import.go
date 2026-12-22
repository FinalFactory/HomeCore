package ingest

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/einvoice"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

func Entity(ctx context.Context, t pgx.Tx, name, country, vat string) (string, error) {
	var id string
	e := t.QueryRow(ctx, "select id from acc.entities where lower(name)=lower($1) and country=$2 and (vat_id=$3 or $3='') limit 1", name, country, vat).Scan(&id)
	if !errors.Is(e, pgx.ErrNoRows) {
		return id, e
	}
	e = t.QueryRow(ctx, `insert into acc.entities(name,country,eu_member,vat_id,pseudonym_code,kind) values($1,$2,$3,$4,'VENDOR_'||(select count(*)+1000 from acc.entities),'b2b_company') returning id`, name, country, tax.EU(country), vat).Scan(&id)
	return id, e
}

func (s Service) Document(ctx context.Context, data []byte, name, mail string) (string, error) {
	if len(data) == 0 || len(data) > 16<<20 {
		return "", errors.New("invalid size")
	}
	now := time.Now()
	path, h, e := s.Vault.Store(data, name, now)
	if e != nil {
		return "", e
	}
	mime, format, source := "application/xml", "xrechnung_xml", "upload"
	if mail != "" {
		source = "mail"
	}
	a, _ := einvoice.Parse(data)
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		mime, format = "application/pdf", "pdf"
		if a != nil {
			format = "zugferd_pdf"
		}
	} else if !strings.HasSuffix(strings.ToLower(name), ".xml") {
		mime, format = "application/octet-stream", "image"
	}
	var id string
	e = db.Serial(ctx, s.DB, func(t pgx.Tx) error {
		var fresh bool
		var parsed any
		if a != nil {
			parsed = a
		}
		id, fresh, e = s.Vault.Register(ctx, t, data, name, mime, format, source, mail, path, h, parsed)
		if e != nil || !fresh {
			return e
		}
		b := ledger.Booking{Doc: id, Direction: "expense", Payment: now.Format(time.DateOnly), Description: name, Category: "expense"}
		if a != nil {
			b.Number = a.InvoiceNumber
			b.Description = a.Seller.Name + " · " + b.Number
			if !a.InvoiceDate.IsZero() {
				b.Invoice = a.InvoiceDate.Format(time.DateOnly)
				b.Payment = b.Invoice
			}
			if !a.OccurrenceDateTime.IsZero() {
				b.Service = a.OccurrenceDateTime.Format(time.DateOnly)
			}
			if a.Seller.PostalAddress != nil && len(a.Seller.PostalAddress.CountryID) == 2 && a.Seller.Name != "" {
				b.Entity, e = Entity(ctx, t, a.Seller.Name, a.Seller.PostalAddress.CountryID, a.Seller.VATaxRegistration)
				if e != nil {
					return e
				}
			}
			if a.InvoiceCurrencyCode == "EUR" && a.TaxBasisTotal.Sign() > 0 && a.TaxBasisTotal.LessThanOrEqual(decimal.New(tax.MaxCents, -2)) && a.CanValidate() && a.Validate() == nil {
				b.Net = a.TaxBasisTotal.Shift(2).IntPart()
				if len(a.TradeTaxes) != 1 {
					b.Net = 0
					b.Description += " · Steueraufteilung prüfen"
				} else {
					b.Rate = a.TradeTaxes[0].Percent.IntPart()
					if a.TradeTaxes[0].CategoryCode == "AE" {
						b.Category = "service"
					}
				}
				if b.Rate != 7 && b.Rate != 19 && b.Rate != 0 {
					b.Rate = 0
					b.Net = 0
					b.Description += " · Fremdsteuer prüfen"
				}
				if e = match(ctx, t, &b, a.GrandTotal.Shift(2).IntPart()); e != nil {
					return e
				}
			} else {
				b.Description += " · Manuell prüfen"
			}
		}
		_, e = ledger.Record(ctx, t, b, source, "draft", "")
		return e
	})
	return id, e
}

// Link only an unambiguous draft. Posting always requires review.
func match(ctx context.Context, t pgx.Tx, b *ledger.Booking, gross int64) error {
	if gross <= 0 {
		return nil
	}
	list, e := db.List[ledger.Booking](ctx, t, `select to_jsonb(b) from acc.bookings b where entry_type='draft' and gross_cents=$1 and direction=$2 and abs(payment_date-$3::date)<=45
 and case when $4 then finance_tx_id is not null and document_id is null else document_id is not null and finance_tx_id is null end limit 2`, gross, b.Direction, b.Payment, b.Doc != "")
	if e != nil || len(list) != 1 {
		return e
	}
	old := list[0]
	if b.Doc != "" {
		b.CopyFinance(old)
		b.Payment = old.Payment
	} else {
		old.CopyFinance(*b)
		old.Payment = b.Payment
		*b = old
	}
	_, e = t.Exec(ctx, "delete from acc.bookings where id=$1 and entry_type='draft'", old.ID)
	return e
}

func (s Service) Bank(ctx context.Context, raw json.RawMessage) error {
	var tx struct {
		sdk.FinanceTxEvent
		ID, Purpose      string
		Name             string      `json:"counterparty_name"`
		Fee              int64       `json:"fee_cents"`
		Share            int64       `json:"business_share_bps"`
		Original         int64       `json:"original_amount_cents"`
		OriginalCurrency string      `json:"original_currency"`
		FX               json.Number `json:"fx_rate"`
		Transaction      json.RawMessage
	}
	if e := json.Unmarshal(raw, &tx); e != nil {
		return e
	}
	if len(tx.Transaction) > 0 {
		return s.Bank(ctx, tx.Transaction)
	}
	if tx.ID == "" {
		tx.ID = tx.TransactionID
	}
	if uuid.Validate(tx.ID) != nil {
		return fmt.Errorf("invalid feed ID")
	}
	if tx.Status != "booked" {
		return nil
	}
	b := ledger.Booking{Tx: tx.ID, Snapshot: raw, Description: tx.Name + " · " + tx.Purpose, Payment: strings.Split(tx.BookingDate, "T")[0], Direction: "income", Fee: tx.Fee, Original: tx.Original, Currency: tx.OriginalCurrency, FX: tx.FX}
	b.Net = tx.AmountCents
	if b.Net < 0 {
		b.Direction = "expense"
		b.Net = -b.Net
	}
	if tx.Currency != "" && tx.Currency != "EUR" {
		b.Original = tx.AmountCents
		b.Currency = tx.Currency
		b.Net = 0
		b.Description += " · EUR-Abrechnung ergänzen"
	}
	switch tx.BusinessRelevance {
	case "privateinlage", "privatentnahme":
		b.Direction = tx.BusinessRelevance
	case "split":
		if tx.Share < 0 || tx.Share > 10000 || b.Net > tax.MaxCents {
			return errors.New("invalid split")
		}
		b.Net = tax.Round(b.Net*tx.Share, 10000)
	}
	return db.Serial(ctx, s.DB, func(t pgx.Tx) error {
		var posted bool
		if e := t.QueryRow(ctx, "select exists(select from acc.bookings where finance_tx_id=$1 and entry_type<>'draft')", tx.ID).Scan(&posted); e != nil || posted {
			return e
		}
		if _, e := t.Exec(ctx, "update acc.bookings set finance_tx_snapshot=$2,payment_date=$3 where finance_tx_id=$1 and document_id is not null", tx.ID, raw, b.Payment); e != nil {
			return e
		}
		var linked bool
		if e := t.QueryRow(ctx, "select exists(select from acc.bookings where finance_tx_id=$1 and document_id is not null)", tx.ID).Scan(&linked); e != nil || linked {
			return e
		}
		if _, e := t.Exec(ctx, "delete from acc.bookings where finance_tx_id=$1 and entry_type='draft'", tx.ID); e != nil {
			return e
		}
		if e := t.QueryRow(ctx, "select coalesce((select id::text from acc.entities where lower(name)=lower($1) limit 1),'')", tx.Name).Scan(&b.Entity); e != nil {
			return e
		}
		if e := match(ctx, t, &b, b.Net); e != nil {
			return e
		}
		_, e := ledger.Record(ctx, t, b, "core.finance", "draft", "")
		return e
	})
}
