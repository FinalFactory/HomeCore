package api

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/homecore/homecore/modules/accounting/internal/audit"
	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/jackc/pgx/v5"
)

func (s Server) configure(ctx context.Context, actor, route string, raw json.RawMessage) (string, error) {
	var id string
	e := db.Serial(ctx, s.DB, func(t pgx.Tx) error {
		var err error
		switch route {
		case "POST /settings":
			_, err = t.Exec(ctx, `update acc.settings set business_name=j->>'business_name',owner_name=j->>'owner_name',address=j->>'address',city=j->>'city',postcode=j->>'postcode',
 email=j->>'email',phone=j->>'phone',mail_account_id=j->>'mail_account_id',steuernummer=j->>'steuernummer',ust_idnr=j->>'ust_idnr',iban_business=j->>'iban_business',founding_date=nullif(j->>'founding_date','')::date,skr_chart=j->>'skr_chart'
 from (select to_jsonb(s)||$1::jsonb j from acc.settings s) x`, raw)
		case "POST /regimes":
			_, err = t.Exec(ctx, `insert into acc.tax_regimes(effective_from,regime,taxation_method,ustva_frequency,notes)
 select (j->>'effective_from')::date,j->>'regime',j->>'taxation_method',j->>'ustva_frequency',j->>'notes' from(select $1::jsonb j)x`, raw)
			if err == nil {
				_, err = t.Exec(ctx, `update acc.settings set ust_idnr=coalesce($1::jsonb->>'ust_idnr',ust_idnr)`, raw)
			}
		case "POST /entities":
			var a struct {
				ID, Name, Country, Kind, Email, IBAN string
				Mode                                 string            `json:"mor_mode"`
				VAT                                  string            `json:"vat_id"`
				Address                              map[string]string `json:"address_json"`
				W8                                   bool              `json:"w8ben"`
			}
			if json.Unmarshal(raw, &a) != nil || strings.TrimSpace(a.Name) == "" {
				return bad
			}
			if a.Mode == "" {
				a.Mode = "none"
			}
			if a.Address == nil {
				a.Address = map[string]string{}
			}
			err = t.QueryRow(ctx, `insert into acc.entities(id,pseudonym_code,name,country,kind,email,iban,mor_mode,vat_id,address_json,w8ben,eu_member)
 values(coalesce(nullif($1,'')::uuid,gen_random_uuid()),'CUSTOMER_'||(select count(*)+1000 from acc.entities),$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 on conflict(id) do update set name=excluded.name,country=excluded.country,kind=excluded.kind,email=excluded.email,iban=excluded.iban,mor_mode=excluded.mor_mode,vat_id=excluded.vat_id,address_json=excluded.address_json,w8ben=excluded.w8ben,eu_member=excluded.eu_member returning id`, a.ID, a.Name, a.Country, a.Kind, a.Email, a.IBAN, a.Mode, a.VAT, a.Address, a.W8, tax.EU(a.Country)).Scan(&id)
		case "POST /assets":
			var a tax.Asset
			if json.Unmarshal(raw, &a) != nil {
				return bad
			}
			b, e := ledger.Get(ctx, t, a.ID)
			if e != nil || b.Direction != "expense" || b.Entry == "draft" {
				return bad
			}
			switch a.Method {
			case "gwg_instant":
				if b.Net > tax.GWG {
					return bad
				}
				a.Months = 1
			case "digital_1y":
				a.Months = 12
			case "linear_afa":
				if a.Months < 1 || a.Months > 1200 {
					return bad
				}
			default:
				return bad
			}
			cost := b.Gross
			if b.Regime == tax.Regular {
				cost = b.Net
			}
			err = t.QueryRow(ctx, `insert into acc.assets(name,purchase_booking_id,acquisition_date,net_cents,gross_cents,depreciable_cents,method,useful_life_months)
 select $1,$2,$3,$4,$5,$6,$7,$8 where not exists(select from acc.bookings where id=$2 and period_lock_id is not null) returning id`, a.Name, b.ID, b.Service, b.Net, b.Gross, cost, a.Method, a.Months).Scan(&id)
		default:
			return bad
		}
		if err != nil {
			return err
		}
		return db.Log(ctx, t, actor, route, "configuration", id, raw)
	})
	if e == nil && route == "POST /assets" {
		e = audit.Run(ctx, s.DB)
	}
	return id, e
}
