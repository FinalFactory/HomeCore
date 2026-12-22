package audit

import (
	"context"

	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Run refreshes deterministic findings only. Stable fingerprints preserve dismissed warnings.
func Run(ctx context.Context, p *pgxpool.Pool) error {
	return db.Serial(ctx, p, func(t pgx.Tx) error {
		if _, e := t.Exec(ctx, "update acc.audit_findings set status='resolved' where source='deterministic' and status='open'"); e != nil {
			return e
		}
		_, e := t.Exec(ctx, `with active as (
 select b.*,e.kind,e.mor_mode,d.parsed_einvoice_json inv from acc.bookings b
 left join acc.entities e on b.entity_id=e.id left join acc.documents d on d.id=b.document_id
 where b.entry_type<>'reversal' and not exists(select from acc.bookings r where r.reverses_booking_id=b.id)
 ), totals as (
 select extract(year from payment_date)::int yr,
 sum(net_cents) filter(where tax_rule not in ('eu_b2b_rc_out','ust_0_export','oss_eu_b2c')) domestic,
 sum(net_cents) filter(where tax_rule='oss_eu_b2c') oss from active where entry_type<>'draft' and direction='income' group by 1
 ), findings as (
 select b.id,rule,title,sev,b.id::text ref from active b cross join lateral (values
 ('UNMATCHED_BANK_TX','Bankumsatz seit über 7 Tagen offen','warning',entry_type='draft' and finance_tx_id is not null and payment_date<current_date-7),
 ('MISSING_RECEIPT','Ausgabe ohne Beleg, Eigenbeleg prüfen','warning',direction='expense' and gross_cents>0 and document_id is null),
 ('TEN_DAY_RULE_CHECK','10-Tage-Regel und Fälligkeit prüfen','info',recurring and (to_char(payment_date,'MMDD')>='1222' or to_char(payment_date,'MMDD')<='0110')),
 ('REVERSE_CHARGE_13B_SUSPECT','Auslandsleistung auf § 13b prüfen','warning',direction='expense' and country<>'DE' and kind='b2b_company' and vat_cents=0 and tax_rule not like 'rc_13b%'),
 ('REVERSE_CHARGE_13B_DUE','§ 13b Umsatzsteuer fällig, kein Vorsteuerabzug','critical',reverse_charge_vat_cents>0 and vorsteuer_cents=0),
 ('GWG_THRESHOLD_CHECK','Über 800 € netto, AfA prüfen','warning',direction='expense' and category_code='equipment' and net_cents>80000 and not exists(select from acc.assets a where a.purchase_booking_id=b.id)),
 ('DUPLICATE_INVOICE','Mögliche doppelte Rechnung','critical',invoice_number<>'' and exists(select from active a where a.id<>b.id and a.entity_id=b.entity_id and a.invoice_number=b.invoice_number and a.gross_cents=b.gross_cents and abs(a.invoice_date-b.invoice_date)<=365)),
 ('EINVOICE_MISSING_FIELDS','Pflichtfelder der Rechnung prüfen','warning',inv is not null and (coalesce(inv#>>'{Seller,PostalAddress,Line1}','')='' or coalesce(inv#>>'{Seller,VATaxRegistration}','')='' and coalesce(inv#>>'{Seller,FCTaxRegistration}','')='' or coalesce(inv->>'InvoiceNumber','')='' or coalesce(inv->>'OccurrenceDateTime','0001') like '0001%')),
 ('MOR_NET_BOOKING_SUSPECT','Plattformgebühr oder Profil prüfen','warning',direction='income' and platform_fee_cents>0 and (coalesce(mor_mode,'none')='none' or mor_mode='gross_plus_fee' and entry_type='draft'))
 ) rules(rule,title,sev,hit) where hit
 union all
 select null::uuid,rule,concat(yr,' · ',rule,' ≥ ',pct,'%'),case when pct>=95 then 'critical' else 'warning' end,yr::text from totals
 cross join lateral (values ('KU_THRESHOLD_25K',domestic,2500000),('KU_THRESHOLD_100K',domestic,10000000),('OSS_THRESHOLD_10K',oss,1000000)) limits(rule,amount,cap)
 cross join lateral (select max(n) pct from unnest(array[70,85,95,100]) n where amount*100>=cap*n) step where pct is not null
 )
 insert into acc.audit_findings(source,severity,rule_code,booking_id,title,fingerprint)
 select 'deterministic',sev,rule,id,title,rule||':'||ref from findings
 on conflict(fingerprint) do update set severity=excluded.severity,title=excluded.title,status='open'
 where acc.audit_findings.status<>'dismissed'`)
		return e
	})
}
