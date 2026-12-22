package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/homecore/homecore/modules/finance/internal/db"
	"github.com/homecore/homecore/modules/finance/internal/ingest"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

const match = `(purpose ilike $1 or counterparty_name ilike $1 or normalized_merchant ilike $1 or counterparty_iban ilike $1 or bank_reference ilike $1)`
const scoped = `($2 in ('','all') or ($2='business' and business) or ($2='private' and account_scope<>'business' and not business))`

func (s Server) transactions(r *http.Request) (any, error) {
	q := r.URL.Query()
	order := "booking_date desc,id desc"
	cursor := "(booking_date,id)<(select booking_date,id from finance_entries where id=nullif($9,'')::uuid)"
	gate := "true"
	if strings.HasPrefix(r.Pattern, "GET /feed/") {
		gate = "business"
		order = "updated_at,id"
		cursor = "(updated_at,id)>(select updated_at,id from finance_entries where business and id=nullif($9,'')::uuid)"
	}
	return s.one(r.Context(), `with page as (select * from finance_entries where `+gate+` and ($1='%%' or `+match+`) and `+scoped+`
 and ($3='' or account_id=nullif($3,'')::uuid) and ($4='' or category_id=nullif($4,'')::uuid)
 and ($5='' or business_relevance=$5) and (not $6::boolean or category_id is null)
 and ($7='' or updated_at>=nullif($7,'')::timestamptz) and ($8='' or status=$8)
 and ($9='' or `+cursor+`) order by `+order+` limit 101),
 results as (select * from page order by `+order+` limit 100)
 select json_build_object('transactions',coalesce(json_agg(to_jsonb(t)-'raw_payload'-'business' order by `+order+`),'[]'),
 'next_cursor',(select id from page where (select count(*) from page)>100 order by `+order+` offset 99 limit 1)) from results t`,
		sdk.LikePattern(q.Get("q")), q.Get("scope"), q.Get("account_id"), q.Get("category_id"), q.Get("business_relevance"), q.Get("untagged") == "true", q.Get("since"), q.Get("status"), q.Get("cursor"))
}

func (s Server) detail(r *http.Request) (any, error) {
	data, err := s.one(r.Context(), `select case when $2::boolean and not business then null when $2 then to_jsonb(t)-'raw_payload'-'business' else to_jsonb(t)-'business' end from finance_entries t where id=$1`, r.PathValue("id"), strings.HasPrefix(r.Pattern, "GET /feed/"))
	if err == nil && data == nil {
		return nil, denied
	}
	return data, err
}

func (s Server) overview(ctx context.Context, scope string) (json.RawMessage, error) {
	// Round the business part once and assign the residual cents to private.
	return s.one(ctx, `with amounts as (
 select category_id,currency,date_trunc('month',booking_date)::date as month,
 amount_cents::numeric+coalesce(fee_cents,0) as total,
 case when business_relevance='split' then business_share_bps when business then 10000 else 0 end as bps
 from finance_entries where status='booked' and linked_transfer_tx_id is null
 and booking_date>=date_trunc('month',current_date)-interval '5 months'),
 entries as (select *,case $1 when 'business' then round(total*bps/10000)
 when 'private' then total-round(total*bps/10000) else total end as net from amounts
 where ($1<>'business' or bps>0) and ($1<>'private' or bps<10000)),
 balances as (select currency,sum(current_balance_cents) as balance_cents from finance_accounts where not archived and ($1 in ('','all') or scope=$1) group by currency),
 cash as (select month,currency,sum(greatest(net,0)) income_cents,sum(least(net,0)) expense_cents from entries group by month,currency),
 categories as (select coalesce(c.name,'Uncategorized') name,e.currency,-sum(e.net) spent_cents,max(c.monthly_budget_cents) filter(where c.currency=e.currency) budget_cents
 from entries e left join finance_categories c on c.id=e.category_id where e.month=date_trunc('month',current_date) and net<0 group by c.name,e.currency)
 select json_build_object('balances',coalesce((select json_agg(b order by currency) from balances b),'[]'),
 'cashflow',coalesce((select json_agg(f order by month,currency) from cash f),'[]'),
 'categories',coalesce((select json_agg(c order by spent_cents desc,name,currency) from categories c),'[]'))`, scope)
}

func (s Server) createEntry(r *http.Request) (any, error) {
	var v struct {
		Account string `json:"account_id"`
		ingest.Entry
	}
	if err := read(r, &v); err != nil {
		return nil, err
	}
	var report ingest.Report
	err := pgx.BeginFunc(r.Context(), s.Pool, func(tx pgx.Tx) error {
		var err error
		report, err = ingest.Apply(r.Context(), tx, v.Account, []ingest.Entry{v.Entry})
		return err
	})
	return report, err
}

func (s Server) edit(r *http.Request) (any, error) {
	ctx := r.Context()
	id := r.PathValue("id")
	return s.write(r, "transactions", "normalized_merchant category_id tags business_relevance business_share_bps", `,llm_status='manual_override',llm_confidence=null,updated_at=clock_timestamp()`, func(tx pgx.Tx) error { return db.Changed(ctx, tx, id, sdk.SubjectFinanceTxUpdated) })
}

func (s Server) deleteEntry(r *http.Request) (any, error) {
	return s.one(r.Context(), `with gone as (delete from finance_transactions where id=$1 and linked_transfer_tx_id is null returning *),
 balance as (update finance_accounts a set current_balance_cents=current_balance_cents-t.amount_cents-coalesce(t.fee_cents,0) from gone t where a.id=t.account_id and t.status='booked')
 select json_build_object('id',id) from gone`, r.PathValue("id"))
}

func (s Server) promote(r *http.Request) (any, error) {
	return s.one(r.Context(), `insert into finance_rules(counterparty_iban,substring,normalized_merchant,category_id,tags,business_relevance,business_share_bps)
 select nullif(counterparty_iban,''),case when nullif(counterparty_iban,'') is null then coalesce(nullif(counterparty_name,''),purpose) end,
 normalized_merchant,category_id,tags,business_relevance,business_share_bps from finance_transactions where id=$1 returning to_jsonb(finance_rules)`, r.PathValue("id"))
}
