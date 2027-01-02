package api

import (
	"context"
	"math"
	"net/http"
	"strings"
	"time"
)

type analyticsRange struct {
	From     string
	To       string
	PrevFrom string
	PrevTo   string
	Months   int
}

func resolveAnalyticsRange(rangeKey, rawFrom, rawTo string, now time.Time) analyticsRange {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	firstOfMonth := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	var start, end time.Time
	end = today
	if rawFrom != "" || rawTo != "" {
		if t, err := time.Parse(time.DateOnly, rawFrom); err == nil {
			start = t
		} else {
			start = firstOfMonth.AddDate(0, -5, 0)
		}
		if t, err := time.Parse(time.DateOnly, rawTo); err == nil {
			end = t
		}
	} else {
		switch strings.ToLower(strings.TrimSpace(rangeKey)) {
		case "this_month", "1m":
			start = firstOfMonth
		case "last_month":
			start = firstOfMonth.AddDate(0, -1, 0)
			end = firstOfMonth.AddDate(0, 0, -1)
		case "3m":
			start = firstOfMonth.AddDate(0, -2, 0)
		case "12m", "1y":
			start = firstOfMonth.AddDate(0, -11, 0)
		case "ytd":
			start = time.Date(now.Year(), 1, 1, 0, 0, 0, 0, time.UTC)
		case "last_year":
			start = time.Date(now.Year()-1, 1, 1, 0, 0, 0, 0, time.UTC)
			end = time.Date(now.Year()-1, 12, 31, 0, 0, 0, 0, time.UTC)
		case "all":
			start = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
		default: // 6m
			start = firstOfMonth.AddDate(0, -5, 0)
		}
	}
	if end.Before(start) {
		start, end = end, start
	}
	spanDays := int(end.Sub(start).Hours()/24) + 1
	prevEnd := start.AddDate(0, 0, -1)
	prevStart := prevEnd.AddDate(0, 0, -(spanDays - 1))
	months := (end.Year()-start.Year())*12 + int(end.Month()-start.Month()) + 1
	if months < 1 {
		months = 1
	}
	return analyticsRange{
		From:     start.Format(time.DateOnly),
		To:       end.Format(time.DateOnly),
		PrevFrom: prevStart.Format(time.DateOnly),
		PrevTo:   prevEnd.Format(time.DateOnly),
		Months:   months,
	}
}

func (s Server) analytics(r *http.Request) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	scope := q.Get("scope")
	if scope != "private" && scope != "business" {
		scope = "all"
	}
	accountID := strings.TrimSpace(q.Get("account_id"))
	groupBy := strings.ToLower(strings.TrimSpace(q.Get("group_by")))
	if groupBy != "merchant" {
		groupBy = "iban"
	}
	rng := resolveAnalyticsRange(q.Get("range"), q.Get("from"), q.Get("to"), time.Now().UTC())
	currency := strings.ToUpper(strings.TrimSpace(q.Get("currency")))

	// Determine primary currency if not specified.
	var currencies []string
	if rows, err := s.Pool.Query(ctx, `SELECT DISTINCT currency FROM finance_accounts WHERE NOT archived ORDER BY currency`); err == nil {
		for rows.Next() {
			var c string
			if rows.Scan(&c) == nil && c != "" {
				currencies = append(currencies, c)
			}
		}
		rows.Close()
	}
	if len(currencies) == 0 {
		currencies = []string{"EUR"}
	}
	if currency == "" {
		currency = currencies[0]
		for _, c := range currencies {
			if c == "EUR" {
				currency = "EUR"
				break
			}
		}
	}

	// Build scoped net-amount CTE reused across analytics queries.
	// Note: $1=scope, $2=currency, $3=account_id, $4=from, $5=to
	const scopedBase = `
		WITH raw_entries AS (
			SELECT e.id, e.account_id, e.account_scope, e.booking_date,
			       date_trunc('month', e.booking_date)::date AS month,
			       e.currency, e.category_id, e.tags,
			       coalesce(nullif(trim(e.normalized_merchant),''), nullif(trim(e.counterparty_name),''), 'Unknown') AS merchant_name,
			       coalesce(nullif(trim(e.counterparty_iban),''), '') AS iban,
			       coalesce(nullif(trim(e.counterparty_bic),''), '') AS bic,
			       coalesce(e.purpose, '') AS purpose,
			       coalesce(trim(e.bank_reference), '') AS bank_reference,
			       e.linked_transfer_tx_id,
			       e.amount_cents::numeric + coalesce(e.fee_cents, 0) AS total_raw,
			       coalesce(e.fee_cents, 0) AS fee_cents,
			       CASE WHEN e.business_relevance = 'split' THEN e.business_share_bps
			            WHEN e.business THEN 10000 ELSE 0 END AS bps
			FROM finance_entries e
			WHERE e.status = 'booked'
			  AND e.currency = $2
			  AND ($3 = '' OR e.account_id = nullif($3, '')::uuid)
		),
		scoped_entries AS (
			SELECT *,
			       CASE $1
			         WHEN 'business' THEN round(total_raw * bps / 10000)::bigint
			         WHEN 'private'  THEN (total_raw - round(total_raw * bps / 10000))::bigint
			         ELSE total_raw::bigint
			       END AS net_cents
			FROM raw_entries
			WHERE ($1 <> 'business' OR bps > 0)
			  AND ($1 <> 'private' OR bps < 10000)
		),
		period_entries AS (
			SELECT * FROM scoped_entries
			WHERE booking_date BETWEEN $4::date AND $5::date
			  AND linked_transfer_tx_id IS NULL
		)
	`

	// 1. KPIs + Period-over-period comparison
	var netWorth, income, expense, feeTotal, untaggedCents, transferVol, fixedMonthly int64
	var txCount, untaggedCount int
	var prevIncome, prevExpense int64
	var actualMonths int
	err := s.Pool.QueryRow(ctx, `
		SELECT coalesce(sum(current_balance_cents), 0)
		FROM finance_accounts
		WHERE NOT archived AND currency = $2
		  AND ($1 = 'all' OR scope = $1)
		  AND ($3 = '' OR id = nullif($3,'')::uuid)
	`, scope, currency, accountID).Scan(&netWorth)
	if err != nil {
		return nil, err
	}

	err = s.Pool.QueryRow(ctx, scopedBase+`
		SELECT
			coalesce(sum(greatest(net_cents, 0)), 0),
			coalesce(sum(least(net_cents, 0)), 0),
			coalesce(sum(abs(fee_cents)), 0),
			count(*),
			count(*) FILTER (WHERE category_id IS NULL),
			coalesce(sum(abs(net_cents)) FILTER (WHERE category_id IS NULL), 0),
			greatest(1, count(DISTINCT month))
		FROM period_entries
	`, scope, currency, accountID, rng.From, rng.To).Scan(
		&income, &expense, &feeTotal, &txCount, &untaggedCount, &untaggedCents, &actualMonths,
	)
	if err != nil {
		return nil, err
	}

	_ = s.Pool.QueryRow(ctx, scopedBase+`
		SELECT coalesce(sum(abs(net_cents)) / 2, 0)
		FROM scoped_entries
		WHERE booking_date BETWEEN $4::date AND $5::date
		  AND linked_transfer_tx_id IS NOT NULL
	`, scope, currency, accountID, rng.From, rng.To).Scan(&transferVol)

	_ = s.Pool.QueryRow(ctx, scopedBase+`
		SELECT
			coalesce(sum(greatest(net_cents, 0)), 0),
			coalesce(sum(least(net_cents, 0)), 0)
		FROM scoped_entries
		WHERE booking_date BETWEEN $4::date AND $5::date
		  AND linked_transfer_tx_id IS NULL
	`, scope, currency, accountID, rng.PrevFrom, rng.PrevTo).Scan(&prevIncome, &prevExpense)

	_ = s.Pool.QueryRow(ctx, `
		SELECT coalesce(sum(
			CASE r.frequency
				WHEN 'quarterly' THEN round(abs(r.expected_amount_cents)::numeric / 3)::bigint
				WHEN 'yearly'    THEN round(abs(r.expected_amount_cents)::numeric / 12)::bigint
				ELSE abs(r.expected_amount_cents)
			END
		), 0)
		FROM finance_recurring r
		JOIN finance_accounts a ON a.id = r.account_id
		WHERE NOT a.archived AND r.currency = $2
		  AND ($1 = 'all' OR a.scope = $1)
		  AND ($3 = '' OR a.id = nullif($3,'')::uuid)
	`, scope, currency, accountID).Scan(&fixedMonthly)

	net := income + expense
	prevNet := prevIncome + prevExpense
	savingsRate := 0.0
	if income > 0 {
		savingsRate = math.Round(float64(net)*1000/float64(income)) / 10
	}
	divMonths := int64(rng.Months)
	if q.Get("range") == "all" {
		divMonths = int64(actualMonths)
	}
	if divMonths < 1 {
		divMonths = 1
	}

	// 2. Monthly series (up to 24 months covering the range)
	type monthRow struct {
		Month        string  `json:"month"`
		IncomeCents  int64   `json:"income_cents"`
		ExpenseCents int64   `json:"expense_cents"`
		NetCents     int64   `json:"net_cents"`
		SavingsRate  float64 `json:"savings_rate_pct"`
		TxCount      int     `json:"tx_count"`
		BalanceCents int64   `json:"balance_cents"`
	}
	monthly := make([]monthRow, 0)
	mRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT to_char(month, 'YYYY-MM'),
		       coalesce(sum(greatest(net_cents, 0)), 0),
		       coalesce(sum(least(net_cents, 0)), 0),
		       coalesce(sum(net_cents), 0),
		       count(*)
		FROM period_entries
		GROUP BY month
		ORDER BY month ASC
	`, scope, currency, accountID, rng.From, rng.To)
	if err != nil {
		return nil, err
	}
	for mRows.Next() {
		var mr monthRow
		if mRows.Scan(&mr.Month, &mr.IncomeCents, &mr.ExpenseCents, &mr.NetCents, &mr.TxCount) == nil {
			if mr.IncomeCents > 0 {
				mr.SavingsRate = math.Round(float64(mr.NetCents)*1000/float64(mr.IncomeCents)) / 10
			}
			monthly = append(monthly, mr)
		}
	}
	mRows.Close()
	// Back-calculate approximate end-of-month balance from current net worth.
	runningBal := netWorth
	for i := len(monthly) - 1; i >= 0; i-- {
		monthly[i].BalanceCents = runningBal
		runningBal -= monthly[i].NetCents
	}

	// 3. Categories breakdown + 6-month trend per category
	type catRow struct {
		ID                 string  `json:"id"`
		Name               string  `json:"name"`
		Scope              string  `json:"scope"`
		Color              string  `json:"color"`
		Icon               string  `json:"icon"`
		MonthlyBudgetCents *int64  `json:"monthly_budget_cents"`
		TxCount            int     `json:"tx_count"`
		IncomeCents        int64   `json:"income_cents"`
		ExpenseCents       int64   `json:"expense_cents"`
		NetCents           int64   `json:"net_cents"`
		AvgMonthlyCents    int64   `json:"avg_monthly_cents"`
		SharePct           float64 `json:"share_pct"`
		CurrentMonthSpent  int64   `json:"current_month_spent_cents"`
		Trend              []int64 `json:"trend"`
	}
	categories := make([]catRow, 0)
	cRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT coalesce(c.id::text, ''),
		       coalesce(c.name, 'Uncategorized'),
		       coalesce(c.scope, 'both'),
		       coalesce(c.color, ''),
		       coalesce(c.icon, ''),
		       c.monthly_budget_cents,
		       count(p.id),
		       coalesce(sum(greatest(p.net_cents, 0)), 0),
		       coalesce(sum(abs(least(p.net_cents, 0))), 0),
		       coalesce(sum(p.net_cents), 0),
		       coalesce(sum(abs(least(p.net_cents, 0))) FILTER (WHERE p.month = date_trunc('month', current_date)::date), 0)
		FROM period_entries p
		LEFT JOIN finance_categories c ON c.id = p.category_id
		GROUP BY c.id, c.name, c.scope, c.color, c.icon, c.monthly_budget_cents
		ORDER BY coalesce(sum(abs(least(p.net_cents, 0))), 0) DESC, coalesce(sum(greatest(p.net_cents, 0)), 0) DESC, coalesce(c.name, 'Uncategorized') ASC
	`, scope, currency, accountID, rng.From, rng.To)
	if err != nil {
		return nil, err
	}
	totalSpentAbs := -expense
	for cRows.Next() {
		var cr catRow
		if cRows.Scan(&cr.ID, &cr.Name, &cr.Scope, &cr.Color, &cr.Icon, &cr.MonthlyBudgetCents,
			&cr.TxCount, &cr.IncomeCents, &cr.ExpenseCents, &cr.NetCents, &cr.CurrentMonthSpent) == nil {
			cr.AvgMonthlyCents = cr.ExpenseCents / divMonths
			if totalSpentAbs > 0 && cr.ExpenseCents > 0 {
				cr.SharePct = math.Round(float64(cr.ExpenseCents)*1000/float64(totalSpentAbs)) / 10
			}
			cr.Trend = make([]int64, 6)
			categories = append(categories, cr)
		}
	}
	cRows.Close()

	// Fill 6-month trend sparklines per category.
	now := time.Now().UTC()
	trendMonths := make([]string, 6)
	monthIdx := map[string]int{}
	for i := 0; i < 6; i++ {
		m := time.Date(now.Year(), now.Month()-5+time.Month(i), 1, 0, 0, 0, 0, time.UTC).Format("2006-01")
		trendMonths[i] = m
		monthIdx[m] = i
	}
	trendStart := trendMonths[0] + "-01"
	trendEnd := time.Date(now.Year(), now.Month()+1, 0, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	catByID := map[string]int{}
	for i, c := range categories {
		catByID[c.ID] = i
	}
	if tRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT coalesce(category_id::text, ''), to_char(month, 'YYYY-MM'), coalesce(sum(abs(least(net_cents, 0))), 0)
		FROM period_entries
		GROUP BY category_id, month
	`, scope, currency, accountID, trendStart, trendEnd); err == nil {
		for tRows.Next() {
			var cid, ym string
			var spent int64
			if tRows.Scan(&cid, &ym, &spent) == nil {
				if idx, ok := catByID[cid]; ok {
					if mi, ok := monthIdx[ym]; ok {
						categories[idx].Trend[mi] = spent
					}
				}
			}
		}
		tRows.Close()
	}

	// 4. Counterparty / IBAN Analytics
	type cpRow struct {
		Key                 string `json:"key"`
		GroupKind           string `json:"group_kind"`
		Name                string `json:"name"`
		IBAN                string `json:"iban"`
		BIC                 string `json:"bic"`
		TxCount             int    `json:"tx_count"`
		ExpenseCents        int64  `json:"expense_cents"`
		IncomeCents         int64  `json:"income_cents"`
		NetCents            int64  `json:"net_cents"`
		AvgCents            int64  `json:"avg_cents"`
		FirstDate           string `json:"first_date"`
		LastDate            string `json:"last_date"`
		TopCategoryID       string `json:"top_category_id"`
		TopCategoryName     string `json:"top_category_name"`
		DuplicateCheckLevel string `json:"duplicate_check_level"`
	}
	groupExpr := `CASE WHEN iban <> '' THEN 'iban:' || iban ELSE 'name:' || lower(merchant_name) END`
	if groupBy == "merchant" {
		groupExpr = `'name:' || lower(merchant_name)`
	}
	counterparties := make([]cpRow, 0)
	cpRows, err := s.Pool.Query(ctx, scopedBase+`,
		grouped AS (
			SELECT `+groupExpr+` AS grp_key,
			       CASE WHEN `+groupExpr+` LIKE 'iban:%' THEN 'iban' ELSE 'merchant' END AS grp_kind,
			       (array_agg(merchant_name ORDER BY booking_date DESC, id DESC))[1] AS name,
			       coalesce(max(nullif(iban, '')), '') AS iban,
			       coalesce(max(nullif(bic, '')), '') AS bic,
			       count(*) AS tx_count,
			       coalesce(sum(abs(least(net_cents, 0))), 0) AS expense_cents,
			       coalesce(sum(greatest(net_cents, 0)), 0) AS income_cents,
			       coalesce(sum(net_cents), 0) AS net_cents,
			       coalesce(round(avg(abs(net_cents)))::bigint, 0) AS avg_cents,
			       min(booking_date)::text AS first_date,
			       max(booking_date)::text AS last_date,
			       mode() WITHIN GROUP (ORDER BY category_id) FILTER (WHERE category_id IS NOT NULL) AS top_cat_id
			FROM period_entries
			GROUP BY 1
		)
		SELECT g.grp_key, g.grp_kind, g.name, g.iban, g.bic, g.tx_count,
		       g.expense_cents, g.income_cents, g.net_cents, g.avg_cents,
		       g.first_date, g.last_date,
		       coalesce(g.top_cat_id::text, ''), coalesce(c.name, ''),
		       coalesce(mp.duplicate_check_level, 'normal')
		FROM grouped g
		LEFT JOIN finance_categories c ON c.id = g.top_cat_id
		LEFT JOIN finance_merchant_profiles mp ON mp.merchant_key = lower(trim(g.name))
		ORDER BY greatest(g.expense_cents, g.income_cents) DESC, g.tx_count DESC
		LIMIT 200
	`, scope, currency, accountID, rng.From, rng.To)
	if err != nil {
		return nil, err
	}
	for cpRows.Next() {
		var cp cpRow
		if cpRows.Scan(&cp.Key, &cp.GroupKind, &cp.Name, &cp.IBAN, &cp.BIC, &cp.TxCount,
			&cp.ExpenseCents, &cp.IncomeCents, &cp.NetCents, &cp.AvgCents,
			&cp.FirstDate, &cp.LastDate, &cp.TopCategoryID, &cp.TopCategoryName, &cp.DuplicateCheckLevel) == nil {
			counterparties = append(counterparties, cp)
		}
	}
	cpRows.Close()

	// 5. Tag breakdown
	type tagRow struct {
		Tag          string `json:"tag"`
		TxCount      int    `json:"tx_count"`
		ExpenseCents int64  `json:"expense_cents"`
		IncomeCents  int64  `json:"income_cents"`
		NetCents     int64  `json:"net_cents"`
	}
	tags := make([]tagRow, 0)
	if tgRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT lower(trim(tg)) AS tag,
		       count(*),
		       coalesce(sum(abs(least(p.net_cents, 0))), 0),
		       coalesce(sum(greatest(p.net_cents, 0)), 0),
		       coalesce(sum(p.net_cents), 0)
		FROM period_entries p, unnest(p.tags) AS tg
		WHERE trim(tg) <> ''
		GROUP BY 1
		ORDER BY coalesce(sum(abs(p.net_cents)), 0) DESC, 1 ASC
		LIMIT 60
	`, scope, currency, accountID, rng.From, rng.To); err == nil {
		for tgRows.Next() {
			var tr tagRow
			if tgRows.Scan(&tr.Tag, &tr.TxCount, &tr.ExpenseCents, &tr.IncomeCents, &tr.NetCents) == nil {
				tags = append(tags, tr)
			}
		}
		tgRows.Close()
	}

	// 6. Per-account period stats
	type acctStat struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Scope        string `json:"scope"`
		AccountType  string `json:"account_type"`
		IBAN         string `json:"iban"`
		Currency     string `json:"currency"`
		Color        string `json:"color"`
		Archived     bool   `json:"archived"`
		BalanceCents int64  `json:"balance_cents"`
		IncomeCents  int64  `json:"income_cents"`
		ExpenseCents int64  `json:"expense_cents"`
		NetCents     int64  `json:"net_cents"`
		TxCount      int    `json:"tx_count"`
	}
	acctStats := make([]acctStat, 0)
	if aRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT a.id::text, a.name, a.scope, a.account_type, coalesce(a.iban,''), a.currency, coalesce(a.color,''), a.archived,
		       a.current_balance_cents,
		       coalesce(sum(greatest(p.net_cents, 0)), 0),
		       coalesce(sum(abs(least(p.net_cents, 0))), 0),
		       coalesce(sum(p.net_cents), 0),
		       count(p.id)
		FROM finance_accounts a
		LEFT JOIN period_entries p ON p.account_id = a.id
		WHERE a.currency = $2 AND ($1 = 'all' OR a.scope = $1)
		GROUP BY a.id
		ORDER BY a.archived ASC, a.scope DESC, a.name ASC
	`, scope, currency, accountID, rng.From, rng.To); err == nil {
		for aRows.Next() {
			var as acctStat
			if aRows.Scan(&as.ID, &as.Name, &as.Scope, &as.AccountType, &as.IBAN, &as.Currency, &as.Color, &as.Archived,
				&as.BalanceCents, &as.IncomeCents, &as.ExpenseCents, &as.NetCents, &as.TxCount) == nil {
				acctStats = append(acctStats, as)
			}
		}
		aRows.Close()
	}

	// 7. Deterministic Insights & Anomaly Detection
	type insightItem struct {
		Kind                string `json:"kind"`
		Severity            string `json:"severity"`
		Title               string `json:"title"`
		Detail              string `json:"detail"`
		TxID                string `json:"tx_id,omitempty"`
		Merchant            string `json:"merchant,omitempty"`
		DuplicateCheckLevel string `json:"duplicate_check_level,omitempty"`
		Amount              int64  `json:"amount_cents,omitempty"`
	}
	insights := make([]insightItem, 0)
	// Budget overruns (current month)
	for _, c := range categories {
		if c.MonthlyBudgetCents != nil && *c.MonthlyBudgetCents > 0 && c.CurrentMonthSpent > *c.MonthlyBudgetCents {
			insights = append(insights, insightItem{
				Kind:     "budget_over",
				Severity: "warning",
				Title:    c.Name + " is over monthly budget",
				Detail:   "Current month spend exceeds the configured budget.",
				Amount:   c.CurrentMonthSpent - *c.MonthlyBudgetCents,
			})
		}
	}
	// Possible duplicate charges in period, honoring each merchant's duplicate_check_level:
	//   strict  = same account, amount, merchant within 7 days
	//   normal  = same account, amount, merchant within 3 days (default)
	//   relaxed = same account, amount, merchant within 3 days AND identical purpose text (and non-conflicting bank reference)
	//   off     = disabled for this merchant
	if dRows, err := s.Pool.Query(ctx, scopedBase+`
		SELECT a.id::text, a.merchant_name, a.booking_date::text, a.net_cents,
		       coalesce(mp.duplicate_check_level, 'normal') AS dup_level
		FROM period_entries a
		LEFT JOIN finance_merchant_profiles mp ON mp.merchant_key = lower(trim(a.merchant_name))
		JOIN period_entries b ON b.account_id = a.account_id
		  AND b.id > a.id
		  AND b.net_cents = a.net_cents
		  AND a.net_cents < 0
		  AND lower(trim(b.merchant_name)) = lower(trim(a.merchant_name))
		  AND (
		    (coalesce(mp.duplicate_check_level, 'normal') = 'strict' AND abs(b.booking_date - a.booking_date) <= 7)
		    OR (coalesce(mp.duplicate_check_level, 'normal') = 'normal' AND abs(b.booking_date - a.booking_date) <= 3)
		    OR (coalesce(mp.duplicate_check_level, 'normal') = 'relaxed'
		        AND abs(b.booking_date - a.booking_date) <= 3
		        AND lower(regexp_replace(trim(coalesce(a.purpose, '')), '\s+', ' ', 'g')) =
		            lower(regexp_replace(trim(coalesce(b.purpose, '')), '\s+', ' ', 'g'))
		        AND (a.bank_reference = '' OR b.bank_reference = '' OR a.bank_reference = b.bank_reference))
		  )
		ORDER BY a.booking_date DESC
		LIMIT 8
	`, scope, currency, accountID, rng.From, rng.To); err == nil {
		for dRows.Next() {
			var tid, merch, dt, dupLevel string
			var amt int64
			if dRows.Scan(&tid, &merch, &dt, &amt, &dupLevel) == nil {
				detail := "Same amount charged twice within 3 days around " + dt + "."
				if dupLevel == "strict" {
					detail = "Same amount charged twice within 7 days around " + dt + " (strict check)."
				} else if dupLevel == "relaxed" {
					detail = "Same amount and identical text charged twice within 3 days around " + dt + "."
				}
				insights = append(insights, insightItem{
					Kind:                "duplicate",
					Severity:            "warning",
					Title:               "Possible duplicate charge: " + merch,
					Detail:              detail,
					TxID:                tid,
					Merchant:            merch,
					DuplicateCheckLevel: dupLevel,
					Amount:              amt,
				})
			}
		}
		dRows.Close()
	}
	// Unusual large expenses (> 2.5x average expense and >= 100 EUR)
	if oRows, err := s.Pool.Query(ctx, scopedBase+`,
		stats AS (
			SELECT coalesce(avg(abs(net_cents)), 0) AS avg_exp FROM period_entries WHERE net_cents < 0
		)
		SELECT p.id::text, p.merchant_name, p.booking_date::text, p.net_cents
		FROM period_entries p, stats s
		WHERE p.net_cents <= -10000 AND s.avg_exp > 0 AND abs(p.net_cents) >= s.avg_exp * 2.5
		ORDER BY abs(p.net_cents) DESC
		LIMIT 5
	`, scope, currency, accountID, rng.From, rng.To); err == nil {
		for oRows.Next() {
			var tid, merch, dt string
			var amt int64
			if oRows.Scan(&tid, &merch, &dt, &amt) == nil {
				insights = append(insights, insightItem{
					Kind:     "outlier",
					Severity: "info",
					Title:    "Large expense: " + merch,
					Detail:   "Booked on " + dt + " — significantly above your average expense.",
					TxID:     tid,
					Amount:   amt,
				})
			}
		}
		oRows.Close()
	}

	return object{
		"period": object{
			"from":         rng.From,
			"to":           rng.To,
			"prev_from":    rng.PrevFrom,
			"prev_to":      rng.PrevTo,
			"months":       divMonths,
			"currency":     currency,
			"trend_months": trendMonths,
		},
		"currencies": currencies,
		"kpis": object{
			"net_worth_cents":           netWorth,
			"income_cents":              income,
			"expense_cents":             expense,
			"net_cents":                 net,
			"savings_rate_pct":          savingsRate,
			"avg_monthly_income_cents":  income / divMonths,
			"avg_monthly_expense_cents": expense / divMonths,
			"fee_cents":                 feeTotal,
			"tx_count":                  txCount,
			"untagged_count":            untaggedCount,
			"untagged_cents":            untaggedCents,
			"transfer_volume_cents":     transferVol,
			"fixed_monthly_cents":       fixedMonthly,
			"prev_income_cents":         prevIncome,
			"prev_expense_cents":        prevExpense,
			"prev_net_cents":            prevNet,
		},
		"monthly":        monthly,
		"categories":     categories,
		"counterparties": counterparties,
		"tags":           tags,
		"accounts":       acctStats,
		"insights":       insights,
	}, nil
}

// Re-link transfers for an account after its scope changes (e.g. private <-> business).
func (s Server) refreshAccountTransfers(ctx context.Context, accountID string) {
	_, _ = s.Pool.Exec(ctx, `
		WITH pairs AS (
			SELECT x.id AS xid, y.id AS yid,
			       CASE WHEN (a.scope, b.scope) IN (('private','business'),('business','private'))
			            THEN CASE WHEN (a.scope='private')=(x.amount_cents<0) THEN 'privateinlage' ELSE 'privatentnahme' END
			            ELSE 'none' END AS rel
			FROM finance_transactions x
			JOIN finance_accounts a ON a.id = x.account_id
			JOIN finance_transactions y ON y.id = x.linked_transfer_tx_id
			JOIN finance_accounts b ON b.id = y.account_id
			WHERE x.account_id = $1::uuid AND x.llm_status <> 'manual_override'
		)
		UPDATE finance_transactions t
		SET business_relevance = p.rel, updated_at = clock_timestamp()
		FROM pairs p
		WHERE t.id IN (p.xid, p.yid) AND t.llm_status <> 'manual_override'
	`, accountID)
}
