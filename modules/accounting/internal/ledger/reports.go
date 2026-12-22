package ledger

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/homecore/homecore/modules/accounting/mappings"
)

type Row struct {
	Tab, Code, Label string
	Cents            int64
	Bookings         []string
}

func Report(ctx context.Context, q db.Query, year int, quarter int) ([]Row, error) {
	m, e := mappings.For(year)
	if e != nil {
		return nil, e
	}
	bookings, e := db.List[Booking](ctx, q, `select to_jsonb(b) from acc.bookings b where entry_type<>'draft' and (euer_tax_year=$1 or extract(year from vat_date)=$1) order by journal_seq`, year)
	if e != nil {
		return nil, e
	}
	assets, e := db.List[tax.Asset](ctx, q, "select to_jsonb(a) from acc.assets a join acc.bookings b on b.id=a.purchase_booking_id where "+Active+" order by a.id")
	if e != nil {
		return nil, e
	}
	rows := map[string]*Row{}
	add := func(tab, key, group, id string, n int64) {
		if n == 0 {
			return
		}
		f := m[key]
		code, label := f[0], f[1]
		if group != "" {
			code = group
		}
		k := tab + code
		if rows[k] == nil {
			rows[k] = &Row{Tab: tab, Code: code, Label: label}
		}
		r := rows[k]
		r.Cents += n
		r.Bookings = append(r.Bookings, id)
	}
	capital := map[string]bool{}
	for _, a := range assets {
		capital[a.ID] = true
		n := tax.Depreciation(a, year)
		add("AVEÜR", "asset", a.Name, a.ID, n)
		key := "asset_afa"
		if a.Method == "gwg_instant" {
			key = "gwg"
		}
		add("EÜR", key, "", a.ID, n)
	}
	for _, b := range bookings {
		if quarter > 0 && int((mustMonth(b.VATDate)-1)/3+1) != quarter {
			continue
		}
		if b.Year == year {
			switch b.Direction {
			case "income":
				key := "income"
				if b.Regime == tax.Regular {
					key = "taxable"
					if b.Rule == "eu_b2b_rc_out" || b.Rule == "ust_0_export" {
						key = "foreign"
					}
				}
				add("EÜR", key, "", b.ID, b.Net)
				add("EÜR", "vat", "", b.ID, b.VAT)
			case "expense":
				if !capital[b.ID] && !capital[b.Reverses] {
					cost := b.Gross
					if b.RC == 0 {
						cost -= b.Input
					}
					add("EÜR", b.Category, "", b.ID, cost)
				}
				if b.RC == 0 {
					add("EÜR", "input", "", b.ID, b.Input)
				}
			default:
				add("EÜR", b.Direction, "", b.ID, b.Gross)
			}
		}
		if !strings.HasPrefix(b.VATDate, fmt.Sprint(year)) {
			continue
		}
		due := b.RC - b.Input
		if b.Direction == "income" {
			switch b.Rule {
			case "eu_b2b_rc_out":
				add("ZM", "zm", b.VATID, b.ID, b.Net)
			case "oss_eu_b2c":
				add("OSS", "oss_eu_b2c", b.Country, b.ID, b.Net)
				continue
			case "ku_19", "ust_0":
				continue
			}
			due += b.VAT
			add("UStVA", b.Rule, "", b.ID, b.Net)
		} else if strings.HasPrefix(b.Rule, "rc_13b") {
			add("UStVA", b.Rule, "", b.ID, b.Net)
			key := "rcEU"
			if b.Rule == "rc_13b_noneu_in" {
				key = "rcOther"
			}
			add("UStVA", key, "", b.ID, b.RC)
			add("UStVA", "rcInput", "", b.ID, b.Input)
		} else {
			add("UStVA", "vorsteuer", "", b.ID, b.Input)
		}
		add("UStVA", "balance", "", b.ID, due)
	}
	out := []Row{}
	for _, r := range rows {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Tab+out[i].Code < out[j].Tab+out[j].Code })
	return out, nil
}

func mustMonth(s string) int { return int(s[5]-'0')*10 + int(s[6]-'0') }
