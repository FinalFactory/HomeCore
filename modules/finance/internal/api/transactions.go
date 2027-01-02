package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/finalfactory/finalcloud/modules/finance/internal/db"
	"github.com/finalfactory/finalcloud/modules/finance/internal/ingest"
	"github.com/finalfactory/finalcloud/modules/finance/internal/tagger"
	sdk "github.com/finalfactory/finalcloud/sdk/go"
	"github.com/jackc/pgx/v5"
)

const match = `(purpose ilike $1 or counterparty_name ilike $1 or normalized_merchant ilike $1 or counterparty_iban ilike $1 or bank_reference ilike $1)`
const scoped = `($2 in ('','all') or ($2='business' and business) or ($2='private' and account_scope<>'business' and not business))`

func parseOptionalInt64(raw string) *int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return nil
	}
	return &n
}

func (s Server) transactions(r *http.Request) (any, error) {
	q := r.URL.Query()
	isFeed := strings.HasPrefix(r.Pattern, "GET /feed/")
	order := "booking_date desc,id desc"
	cursor := "(booking_date,id)<(select booking_date,id from finance_entries where id=nullif($9,'')::uuid)"
	gate := "true"
	if isFeed {
		gate = "business"
		order = "updated_at,id"
		cursor = "(updated_at,id)>(select updated_at,id from finance_entries where business and id=nullif($9,'')::uuid)"
	} else {
		switch q.Get("sort") {
		case "date_asc":
			order = "booking_date asc,id asc"
			cursor = "(booking_date,id)>(select booking_date,id from finance_entries where id=nullif($9,'')::uuid)"
		case "amount_desc":
			order = "abs(amount_cents) desc,booking_date desc,id desc"
			cursor = "true"
		case "amount_asc":
			order = "abs(amount_cents) asc,booking_date desc,id desc"
			cursor = "true"
		}
	}

	ibanFilter := ingest.IBAN(q.Get("counterparty_iban"))
	merchantFilter := strings.TrimSpace(q.Get("merchant"))
	tagFilter := strings.ToLower(strings.TrimSpace(q.Get("tag")))
	direction := strings.ToLower(strings.TrimSpace(q.Get("direction")))
	fromDate := strings.TrimSpace(q.Get("from"))
	toDate := strings.TrimSpace(q.Get("to"))
	minCents := parseOptionalInt64(q.Get("min_cents"))
	maxCents := parseOptionalInt64(q.Get("max_cents"))

	extraWhere := `
		AND ($10 = '' OR counterparty_iban = $10)
		AND ($11 = '' OR lower(coalesce(nullif(trim(normalized_merchant),''), counterparty_name, '')) = lower($11))
		AND ($12 = '' OR EXISTS (SELECT 1 FROM unnest(tags) tg WHERE lower(trim(tg)) = $12))
		AND ($13 = '' OR ($13 = 'in' AND amount_cents > 0 AND linked_transfer_tx_id IS NULL)
		              OR ($13 = 'out' AND amount_cents < 0 AND linked_transfer_tx_id IS NULL)
		              OR ($13 = 'transfers' AND linked_transfer_tx_id IS NOT NULL))
		AND ($14 = '' OR booking_date >= nullif($14,'')::date)
		AND ($15 = '' OR booking_date <= nullif($15,'')::date)
		AND ($16::bigint IS NULL OR abs(amount_cents) >= $16)
		AND ($17::bigint IS NULL OR abs(amount_cents) <= $17)
	`

	return s.one(r.Context(), `
		WITH filtered AS (
			SELECT * FROM finance_entries
			WHERE `+gate+`
			  AND ($1='%%' OR `+match+`)
			  AND `+scoped+`
			  AND ($3='' OR account_id=nullif($3,'')::uuid)
			  AND ($4='' OR category_id=nullif($4,'')::uuid)
			  AND ($5='' OR business_relevance=$5)
			  AND (NOT $6::boolean OR category_id IS NULL)
			  AND ($7='' OR updated_at>=nullif($7,'')::timestamptz)
			  AND ($8='' OR status=$8)
			  `+extraWhere+`
		),
		summary AS (
			SELECT count(*) AS total_count,
			       coalesce(sum(greatest(amount_cents, 0)) FILTER (WHERE linked_transfer_tx_id IS NULL), 0) AS income_cents,
			       coalesce(sum(least(amount_cents, 0)) FILTER (WHERE linked_transfer_tx_id IS NULL), 0) AS expense_cents,
			       coalesce(sum(amount_cents) FILTER (WHERE linked_transfer_tx_id IS NULL), 0) AS net_cents
			FROM filtered
		),
		page AS (
			SELECT * FROM filtered
			WHERE ($9='' OR `+cursor+`)
			ORDER BY `+order+`
			LIMIT 101
		),
		results AS (SELECT * FROM page ORDER BY `+order+` LIMIT 100)
		SELECT json_build_object(
			'transactions', coalesce((SELECT json_agg(to_jsonb(t)-'raw_payload'-'business' ORDER BY `+order+`) FROM results t), '[]'),
			'next_cursor', (SELECT id FROM page WHERE (SELECT count(*) FROM page)>100 ORDER BY `+order+` OFFSET 99 LIMIT 1),
			'summary', (SELECT to_jsonb(s) FROM summary s)
		)
	`,
		sdk.LikePattern(q.Get("q")), q.Get("scope"), q.Get("account_id"), q.Get("category_id"),
		q.Get("business_relevance"), q.Get("untagged") == "true", q.Get("since"), q.Get("status"), q.Get("cursor"),
		ibanFilter, merchantFilter, tagFilter, direction, fromDate, toDate, minCents, maxCents,
	)
}

func (s Server) exportCSV(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ibanFilter := ingest.IBAN(q.Get("counterparty_iban"))
	merchantFilter := strings.TrimSpace(q.Get("merchant"))
	tagFilter := strings.ToLower(strings.TrimSpace(q.Get("tag")))
	direction := strings.ToLower(strings.TrimSpace(q.Get("direction")))
	fromDate := strings.TrimSpace(q.Get("from"))
	toDate := strings.TrimSpace(q.Get("to"))

	rows, err := s.Pool.Query(r.Context(), `
		SELECT e.booking_date::text, coalesce(e.value_date::text,''), a.name, a.scope,
		       coalesce(e.normalized_merchant,''), coalesce(e.counterparty_name,''), coalesce(e.counterparty_iban,''),
		       coalesce(c.name,''), array_to_string(e.tags, ', '), e.business_relevance, coalesce(e.business_share_bps::text,''),
		       e.amount_cents, e.currency, coalesce(e.purpose,''), e.status
		FROM finance_entries e
		JOIN finance_accounts a ON a.id = e.account_id
		LEFT JOIN finance_categories c ON c.id = e.category_id
		WHERE ($1='%%' OR `+match+`)
		  AND `+scoped+`
		  AND ($3='' OR e.account_id=nullif($3,'')::uuid)
		  AND ($4='' OR e.category_id=nullif($4,'')::uuid)
		  AND ($5='' OR e.business_relevance=$5)
		  AND (NOT $6::boolean OR e.category_id IS NULL)
		  AND ($7='' OR e.counterparty_iban=$7)
		  AND ($8='' OR lower(coalesce(nullif(trim(e.normalized_merchant),''), e.counterparty_name, ''))=lower($8))
		  AND ($9='' OR EXISTS (SELECT 1 FROM unnest(e.tags) tg WHERE lower(trim(tg))=$9))
		  AND ($10='' OR ($10='in' AND e.amount_cents>0 AND e.linked_transfer_tx_id IS NULL)
		              OR ($10='out' AND e.amount_cents<0 AND e.linked_transfer_tx_id IS NULL)
		              OR ($10='transfers' AND e.linked_transfer_tx_id IS NOT NULL))
		  AND ($11='' OR e.booking_date>=nullif($11,'')::date)
		  AND ($12='' OR e.booking_date<=nullif($12,'')::date)
		ORDER BY e.booking_date DESC, e.id DESC
		LIMIT 20000
	`, sdk.LikePattern(q.Get("q")), q.Get("scope"), q.Get("account_id"), q.Get("category_id"),
		q.Get("business_relevance"), q.Get("untagged") == "true", ibanFilter, merchantFilter, tagFilter, direction, fromDate, toDate)
	if err != nil {
		http.Error(w, "export failed", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="finance-transactions.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	_ = cw.Write([]string{
		"Booking Date", "Value Date", "Account", "Account Scope", "Merchant", "Counterparty",
		"Counterparty IBAN", "Category", "Tags", "Business Relevance", "Business Share %",
		"Amount", "Currency", "Purpose", "Status",
	})
	for rows.Next() {
		var bdate, vdate, acct, ascope, merch, cp, iban, cat, tags, rel, bps, cur, purpose, status string
		var cents int64
		if rows.Scan(&bdate, &vdate, &acct, &ascope, &merch, &cp, &iban, &cat, &tags, &rel, &bps, &cents, &cur, &purpose, &status) == nil {
			sharePct := ""
			if bps != "" {
				if n, err := strconv.Atoi(bps); err == nil {
					sharePct = fmt.Sprintf("%.2f", float64(n)/100.0)
				}
			}
			amt := fmt.Sprintf("%.2f", float64(cents)/100.0)
			_ = cw.Write([]string{bdate, vdate, acct, ascope, merch, cp, iban, cat, tags, rel, sharePct, amt, cur, purpose, status})
		}
	}
	cw.Flush()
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

func (s Server) resetTransaction(r *http.Request) (any, error) {
	id := r.PathValue("id")
	var req struct {
		ClearFields *bool `json:"clear_fields"`
		Retag       bool  `json:"retag"`
	}
	if r.ContentLength > 0 {
		if err := read(r, &req); err != nil {
			return nil, err
		}
	}
	clearFields := req.ClearFields == nil || *req.ClearFields
	if err := s.tagger().ResetOne(r.Context(), id, clearFields); err != nil {
		return nil, msgErr{code: 502, msg: err.Error()}
	}
	return s.one(r.Context(), `select to_jsonb(t)-'business' from finance_entries t where id=$1`, id)
}

func (s Server) retagTransaction(r *http.Request) (any, error) {
	id := r.PathValue("id")
	if err := s.tagger().RetagOne(r.Context(), id, false); err != nil {
		if errors.Is(err, tagger.ErrNotConfigured) {
			return nil, msgErr{code: 400, msg: err.Error()}
		}
		return nil, msgErr{code: 502, msg: err.Error()}
	}
	return s.one(r.Context(), `select to_jsonb(t)-'business' from finance_entries t where id=$1`, id)
}

func (s Server) bulkTransactions(r *http.Request) (any, error) {
	var req struct {
		IDs               []string `json:"ids"`
		Action            string   `json:"action"`
		CategoryID        *string  `json:"category_id"`
		BusinessRelevance string   `json:"business_relevance"`
		BusinessShareBPS  *int     `json:"business_share_bps"`
		Tag               string   `json:"tag"`
	}
	if err := read(r, &req); err != nil || len(req.IDs) == 0 || len(req.IDs) > 500 {
		return nil, bad
	}
	ctx := r.Context()
	var updated int64
	switch req.Action {
	case "categorize":
		var cat any
		if req.CategoryID != nil && strings.TrimSpace(*req.CategoryID) != "" {
			cat = strings.TrimSpace(*req.CategoryID)
		}
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `
				UPDATE finance_transactions
				SET category_id = $2::uuid, llm_status = 'manual_override', llm_confidence = NULL, updated_at = clock_timestamp()
				WHERE id = ANY($1::uuid[])
				RETURNING id
			`, req.IDs, cat)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			updated = int64(len(ids))
			for _, id := range ids {
				if err := db.Changed(ctx, tx, id, sdk.SubjectFinanceTxUpdated); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	case "relevance":
		rel := strings.TrimSpace(req.BusinessRelevance)
		switch rel {
		case "none", "auto_business", "privateinlage", "privatentnahme", "split":
		default:
			return nil, bad
		}
		var bps any
		if rel == "split" {
			if req.BusinessShareBPS == nil || *req.BusinessShareBPS < 0 || *req.BusinessShareBPS > 10000 {
				return nil, bad
			}
			bps = *req.BusinessShareBPS
		}
		err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
			rows, err := tx.Query(ctx, `
				UPDATE finance_transactions
				SET business_relevance = $2, business_share_bps = $3, llm_status = 'manual_override', llm_confidence = NULL, updated_at = clock_timestamp()
				WHERE id = ANY($1::uuid[])
				RETURNING id
			`, req.IDs, rel, bps)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			updated = int64(len(ids))
			for _, id := range ids {
				if err := db.Changed(ctx, tx, id, sdk.SubjectFinanceTxUpdated); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	case "add_tag":
		tag := strings.TrimSpace(req.Tag)
		if tag == "" {
			return nil, bad
		}
		cmd, err := s.Pool.Exec(ctx, `
			UPDATE finance_transactions
			SET tags = CASE WHEN $2 = ANY(tags) THEN tags ELSE array_append(tags, $2) END,
			    llm_status = 'manual_override', updated_at = clock_timestamp()
			WHERE id = ANY($1::uuid[])
		`, req.IDs, tag)
		if err != nil {
			return nil, err
		}
		updated = cmd.RowsAffected()
	case "reset":
		cmd, err := s.Pool.Exec(ctx, `
			UPDATE finance_transactions
			SET normalized_merchant = NULL, category_id = NULL, tags = '{}',
			    business_relevance = 'none', business_share_bps = NULL,
			    llm_status = 'pending', llm_confidence = NULL, possible_prompt_injection = FALSE,
			    updated_at = clock_timestamp()
			WHERE id = ANY($1::uuid[])
		`, req.IDs)
		if err != nil {
			return nil, err
		}
		updated = cmd.RowsAffected()
		_, _, _ = s.tagger().RunRules(ctx, false)
	case "retag":
		if !s.tagger().IsReady(ctx) {
			return nil, msgErr{code: 400, msg: tagger.ErrNotConfigured.Error()}
		}
		if _, err := s.Pool.Exec(ctx, `
			UPDATE finance_transactions
			SET llm_status = 'pending', llm_confidence = NULL, possible_prompt_injection = FALSE,
			    updated_at = clock_timestamp()
			WHERE id = ANY($1::uuid[])
		`, req.IDs); err != nil {
			return nil, err
		}
		for i := 0; i < len(req.IDs); i += 10 {
			end := min(i+10, len(req.IDs))
			if err := s.tagger().Batch(ctx, req.IDs[i:end]); err != nil {
				return nil, msgErr{code: 502, msg: err.Error()}
			}
			updated += int64(end - i)
		}
	default:
		return nil, bad
	}
	return object{"updated": updated}, nil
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
