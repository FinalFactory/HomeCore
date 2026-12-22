package ledger

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/homecore/homecore/modules/accounting/mappings"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Booking struct {
	tax.Amounts
	ID          string          `json:"id"`
	Entry       string          `json:"entry_type"`
	Direction   string          `json:"direction"`
	Category    string          `json:"category_code"`
	Description string          `json:"description"`
	Number      string          `json:"invoice_number"`
	Invoice     string          `json:"invoice_date"`
	Payment     string          `json:"payment_date"`
	Service     string          `json:"service_date"`
	VATDate     string          `json:"vat_date"`
	Regime      string          `json:"tax_regime_snapshot"`
	Year        int             `json:"euer_tax_year"`
	Rate        int64           `json:"rate"`
	Ten         bool            `json:"is_ten_day_rule"`
	Recurring   bool            `json:"recurring"`
	Country     string          `json:"country"`
	VATID       string          `json:"vat_id"`
	KZ          string          `json:"euer_kennzahl"`
	USt         string          `json:"ustva_kennzahl"`
	SKR03       string          `json:"skr03_code"`
	SKR04       string          `json:"skr04_code"`
	Entity      string          `json:"entity_id,omitempty"`
	Doc         string          `json:"document_id,omitempty"`
	Tx          string          `json:"finance_tx_id,omitempty"`
	Snapshot    json.RawMessage `json:"finance_tx_snapshot"`
	Reason      string          `json:"correction_reason"`
	Reverses    string          `json:"reverses_booking_id,omitempty"`
	Supersedes  string          `json:"supersedes_booking_id,omitempty"`
	Settlement  string          `json:"settlement_id,omitempty"`
	Fee         int64           `json:"platform_fee_cents"`
	Currency    string          `json:"original_currency"`
	Original    int64           `json:"original_amount_cents"`
	FX          json.Number     `json:"fx_rate,omitempty"`
}

const Active = `b.entry_type<>'reversal' and not exists(select 1 from acc.bookings x where x.reverses_booking_id=b.id)`
const domestic = `direction='income' and tax_rule not in ('eu_b2b_rc_out','ust_0_export','oss_eu_b2c')`

type Revenue struct {
	Domestic, Total, Prior, OSS int64
	Founding                    bool
}

func Meter(ctx context.Context, q db.Query, year int, through string) (Revenue, error) {
	var r Revenue
	e := q.QueryRow(ctx, `select coalesce(sum(net_cents) filter(where `+domestic+` and payment_date>=make_date($1,1,1)),0),
 coalesce(sum(net_cents) filter(where payment_date>=make_date($1,1,1)),0),
 coalesce(sum(net_cents) filter(where `+domestic+` and payment_date<make_date($1,1,1)),0),
 coalesce(sum(net_cents) filter(where tax_rule='oss_eu_b2c' and payment_date>=make_date($1,1,1)),0),
 coalesce((select extract(year from founding_date)=$1 from acc.settings),false)
 from acc.bookings where entry_type<>'draft' and direction='income' and payment_date between make_date($1-1,1,1) and $2`, year, through).Scan(&r.Domestic, &r.Total, &r.Prior, &r.OSS, &r.Founding)
	return r, e
}

func Resolve(ctx context.Context, q db.Query, payment, invoice string, addition int64) (string, string, error) {
	var regime, date string
	e := q.QueryRow(ctx, `select regime,(case when taxation_method='ist' then $1::date else $2::date end)::text from acc.tax_regimes
 where effective_from<=case when taxation_method='ist' then $1::date else $2::date end order by effective_from desc limit 1`, payment, invoice).Scan(&regime, &date)
	if e != nil {
		return "", "", e
	}
	d, e := time.Parse(time.DateOnly, date)
	if e != nil {
		return "", "", e
	}
	m, e := Meter(ctx, q, d.Year(), date)
	if e != nil {
		return "", "", e
	}
	return tax.Regime(regime, m.Founding, m.Prior, m.Domestic+addition), date, nil
}

func save(ctx context.Context, q db.Query, b Booking, actor string) error {
	_, e := q.Exec(ctx, `insert into acc.bookings select (jsonb_populate_record(null::acc.bookings,$1::jsonb||jsonb_build_object('created_at',now(),'created_by',$2::text))).*`, b, actor)
	return e
}

func Get(ctx context.Context, q db.Query, id string) (Booking, error) {
	var b Booking
	e := q.QueryRow(ctx, "select to_jsonb(b) from acc.bookings b where id=$1 and "+Active, id).Scan(&b)
	return b, e
}

// Record must run inside db.Serial. Only the server chooses the journal entry type.
func Record(ctx context.Context, q db.Query, b Booking, actor, entry, old string) (Booking, error) {
	b.Settlement = ""
	return record(ctx, q, b, actor, entry, old)
}

func record(ctx context.Context, q db.Query, b Booking, actor, entry, old string) (Booking, error) {
	b.ID = uuid.NewString()
	b.Entry = entry
	b.Reverses = ""
	b.Supersedes = old
	if b.Net < 0 || b.Net > tax.MaxCents || b.Fee < 0 || b.Fee > tax.MaxCents || b.Rate < 0 || b.Rate > 100 {
		return b, errors.New("invalid amount or rate")
	}
	if b.Currency == "" {
		b.Currency = "EUR"
	}
	if b.Invoice == "" {
		b.Invoice = b.Payment
	}
	if b.Service == "" {
		b.Service = b.Invoice
	}
	p, e := time.Parse(time.DateOnly, b.Payment)
	if e != nil {
		return b, e
	}
	s, e := time.Parse(time.DateOnly, b.Service)
	if e != nil {
		return b, e
	}
	b.Year, b.Ten = tax.Year(p, s, b.Recurring)
	var kind, mode string
	b.Country = "DE"
	b.VATID = ""
	if b.Entity != "" {
		if e = q.QueryRow(ctx, "select kind,country,mor_mode,coalesce(vat_id,'') from acc.entities where id=$1", b.Entity).Scan(&kind, &b.Country, &mode, &b.VATID); e != nil {
			return b, e
		}
	}
	split := b.Direction == "income" && mode == "gross_plus_fee" && b.Fee > 0
	if split && entry != "draft" {
		b.Net += b.Fee
	}
	country := b.Country
	if mode == "gross_plus_fee" && b.Direction == "income" {
		country = "DE"
	}
	if b.Direction != "expense" {
		b.Category = b.Direction
	} else {
		switch b.Category {
		case "":
			b.Category = "expense"
		case "expense", "service", "equipment", "fee":
		default:
			return b, errors.New("invalid expense category")
		}
	}
	addition := int64(0)
	if b.Direction == "income" && country == "DE" {
		addition = b.Net
	}
	b.Regime, b.VATDate, e = Resolve(ctx, q, b.Payment, b.Invoice, addition)
	if e != nil {
		return b, e
	}
	b.Amounts = tax.Calculate(b.Net, b.Rate, b.Regime, b.Direction, kind, country, b.Category)
	if b.Rule != "oss_eu_b2c" && b.Rate != 0 && b.Rate != 7 && b.Rate != 19 {
		return b, errors.New("invalid German rate")
	}
	m, e := mappings.For(b.Year)
	if e != nil {
		return b, e
	}
	key := b.Category
	if b.Direction == "income" && b.Regime == tax.Regular {
		key = "taxable"
		if b.Rule == "eu_b2b_rc_out" || b.Rule == "ust_0_export" {
			key = "foreign"
		}
	}
	field := m[key]
	if len(field) != 4 {
		return b, fmt.Errorf("unknown category %s", key)
	}
	b.KZ, b.SKR03, b.SKR04 = field[0], field[2], field[3]
	b.USt = ""
	if b.Direction == "income" || b.RC != 0 {
		if f := m[b.Rule]; len(f) > 0 {
			b.USt = f[0]
		}
	} else if b.Input != 0 {
		b.USt = m["vorsteuer"][0]
	}
	if e = save(ctx, q, b, actor); e != nil {
		return b, e
	}
	if split && entry != "draft" {
		fee := b
		fee.Settlement = b.ID
		fee.Direction = "expense"
		fee.Category = "fee"
		fee.Net = b.Fee
		fee.Fee = 0
		fee.Description = "Provision · " + b.Description
		fee.Original = 0
		fee.Currency = "EUR"
		fee.FX = ""
		if _, e = record(ctx, q, fee, actor, "posted", ""); e != nil {
			return b, e
		}
	}
	return b, nil
}

func CorrectBooking(ctx context.Context, p *pgxpool.Pool, id, actor string, b Booking) (Booking, error) {
	var out Booking
	e := db.Serial(ctx, p, func(t pgx.Tx) error {
		old, e := Get(ctx, t, id)
		if e != nil {
			return e
		}
		if old.Settlement != "" {
			return errors.New("correct the linked settlement")
		}
		if old.Entry == "draft" || strings.TrimSpace(b.Reason) == "" {
			return errors.New("posted booking and reason required")
		}
		reverse := reversal(old, b.Reason)
		if e = save(ctx, t, reverse, actor); e != nil {
			return e
		}
		fees, e := db.List[Booking](ctx, t, "select to_jsonb(b) from acc.bookings b where settlement_id=$1 and "+Active, id)
		if e != nil {
			return e
		}
		for _, fee := range fees {
			if e = save(ctx, t, reversal(fee, b.Reason), actor); e != nil {
				return e
			}
		}
		b.CopyFinance(old)
		if b.Doc == "" {
			b.Doc = old.Doc
		}
		out, e = Record(ctx, t, b, actor, "replacement", id)
		if e != nil {
			return e
		}
		return db.Log(ctx, t, actor, "correct", "booking", id, map[string]Booking{"before": old, "after": out, "reversal": reverse})
	})
	return out, e
}

func reversal(old Booking, reason string) Booking {
	reverse := old
	reverse.Entry = "reversal"
	reverse.ID = uuid.NewString()
	reverse.Reverses = old.ID
	reverse.Supersedes = ""
	reverse.Reason = reason
	reverse.Net = -old.Net
	reverse.Gross = -old.Gross
	reverse.VAT = -old.VAT
	reverse.RC = -old.RC
	reverse.Input = -old.Input
	reverse.Original = -old.Original
	reverse.Fee = -old.Fee
	return reverse
}

func (b *Booking) CopyFinance(old Booking) {
	b.Tx, b.Snapshot = old.Tx, old.Snapshot
	if old.Tx != "" {
		b.Original, b.Currency, b.FX = old.Original, old.Currency, old.FX
	}
}
