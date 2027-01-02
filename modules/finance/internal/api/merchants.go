package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/finalfactory/finalcloud/modules/finance/internal/ingest"
	"github.com/jackc/pgx/v5"
)

func normalizeMerchantKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func validDuplicateCheckLevel(level string) bool {
	switch level {
	case "strict", "normal", "relaxed", "off":
		return true
	default:
		return false
	}
}

func (s Server) listMerchants(r *http.Request) (any, error) {
	return s.one(r.Context(), `
		SELECT coalesce(json_agg(to_jsonb(p) ORDER BY p.display_name ASC), '[]')
		FROM finance_merchant_profiles p
	`)
}

func (s Server) getMerchantProfile(r *http.Request) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	iban := ingest.IBAN(q.Get("iban"))

	if name == "" && iban != "" {
		_ = s.Pool.QueryRow(ctx, `
			SELECT coalesce(nullif(trim(normalized_merchant),''), nullif(trim(counterparty_name),''), '')
			FROM finance_transactions
			WHERE counterparty_iban = $1
			ORDER BY booking_date DESC, id DESC
			LIMIT 1
		`, iban).Scan(&name)
	}
	key := normalizeMerchantKey(name)
	if key == "" {
		return nil, msgErr{code: 400, msg: "merchant name is required"}
	}

	type profileDoc struct {
		MerchantKey         string     `json:"merchant_key"`
		DisplayName         string     `json:"display_name"`
		DuplicateCheckLevel string     `json:"duplicate_check_level"`
		Notes               string     `json:"notes"`
		UpdatedAt           *time.Time `json:"updated_at,omitempty"`
	}
	prof := profileDoc{
		MerchantKey:         key,
		DisplayName:         name,
		DuplicateCheckLevel: "normal",
	}
	var updatedAt time.Time
	err := s.Pool.QueryRow(ctx, `
		SELECT merchant_key, display_name, duplicate_check_level, notes, updated_at
		FROM finance_merchant_profiles
		WHERE merchant_key = $1
	`, key).Scan(&prof.MerchantKey, &prof.DisplayName, &prof.DuplicateCheckLevel, &prof.Notes, &updatedAt)
	if err == nil {
		prof.UpdatedAt = &updatedAt
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	type statsDoc struct {
		TxCount         int      `json:"tx_count"`
		ExpenseCents    int64    `json:"expense_cents"`
		IncomeCents     int64    `json:"income_cents"`
		NetCents        int64    `json:"net_cents"`
		AvgCents        int64    `json:"avg_cents"`
		FirstDate       string   `json:"first_date"`
		LastDate        string   `json:"last_date"`
		Currency        string   `json:"currency"`
		TopCategoryID   string   `json:"top_category_id"`
		TopCategoryName string   `json:"top_category_name"`
		IBANs           []string `json:"ibans"`
	}
	stats := statsDoc{Currency: "EUR", IBANs: []string{}}
	var ibans []string
	err = s.Pool.QueryRow(ctx, `
		WITH matched AS (
			SELECT e.id, e.booking_date, e.currency, e.category_id,
			       coalesce(nullif(trim(e.counterparty_iban),''), '') AS iban,
			       (e.amount_cents + coalesce(e.fee_cents, 0))::bigint AS net_cents
			FROM finance_entries e
			WHERE e.linked_transfer_tx_id IS NULL
			  AND lower(coalesce(nullif(trim(e.normalized_merchant),''), nullif(trim(e.counterparty_name),''), 'Unknown')) = $1
		),
		agg AS (
			SELECT count(*) AS tx_count,
			       coalesce(sum(abs(least(net_cents, 0))), 0) AS expense_cents,
			       coalesce(sum(greatest(net_cents, 0)), 0) AS income_cents,
			       coalesce(sum(net_cents), 0) AS net_cents,
			       coalesce(round(avg(abs(net_cents)))::bigint, 0) AS avg_cents,
			       coalesce(min(booking_date)::text, '') AS first_date,
			       coalesce(max(booking_date)::text, '') AS last_date,
			       coalesce(max(currency), 'EUR') AS currency,
			       mode() WITHIN GROUP (ORDER BY category_id) FILTER (WHERE category_id IS NOT NULL) AS top_cat_id,
			       coalesce(array_agg(DISTINCT iban) FILTER (WHERE iban <> ''), '{}') AS ibans
			FROM matched
		)
		SELECT a.tx_count, a.expense_cents, a.income_cents, a.net_cents, a.avg_cents,
		       a.first_date, a.last_date, a.currency,
		       coalesce(a.top_cat_id::text, ''), coalesce(c.name, ''), a.ibans
		FROM agg a
		LEFT JOIN finance_categories c ON c.id = a.top_cat_id
	`, key).Scan(
		&stats.TxCount, &stats.ExpenseCents, &stats.IncomeCents, &stats.NetCents, &stats.AvgCents,
		&stats.FirstDate, &stats.LastDate, &stats.Currency,
		&stats.TopCategoryID, &stats.TopCategoryName, &ibans,
	)
	if err != nil {
		return nil, err
	}
	if ibans != nil {
		stats.IBANs = ibans
	}
	if iban != "" {
		found := false
		for _, x := range stats.IBANs {
			if x == iban {
				found = true
				break
			}
		}
		if !found {
			stats.IBANs = append([]string{iban}, stats.IBANs...)
		}
	}

	type recentTx struct {
		ID          string `json:"id"`
		BookingDate string `json:"booking_date"`
		AccountName string `json:"account_name"`
		AmountCents int64  `json:"amount_cents"`
		Currency    string `json:"currency"`
		Purpose     string `json:"purpose"`
		Status      string `json:"status"`
		LLMStatus   string `json:"llm_status"`
	}
	recent := make([]recentTx, 0)
	if rows, err := s.Pool.Query(ctx, `
		SELECT e.id::text, e.booking_date::text, a.name, e.amount_cents, e.currency,
		       coalesce(e.purpose, ''), e.status, e.llm_status
		FROM finance_entries e
		JOIN finance_accounts a ON a.id = e.account_id
		WHERE lower(coalesce(nullif(trim(e.normalized_merchant),''), nullif(trim(e.counterparty_name),''), 'Unknown')) = $1
		ORDER BY e.booking_date DESC, e.id DESC
		LIMIT 15
	`, key); err == nil {
		for rows.Next() {
			var tx recentTx
			if rows.Scan(&tx.ID, &tx.BookingDate, &tx.AccountName, &tx.AmountCents, &tx.Currency, &tx.Purpose, &tx.Status, &tx.LLMStatus) == nil {
				recent = append(recent, tx)
			}
		}
		rows.Close()
	}

	return object{
		"profile":             prof,
		"stats":               stats,
		"recent_transactions": recent,
	}, nil
}

func (s Server) saveMerchantProfile(r *http.Request) (any, error) {
	var req struct {
		MerchantKey         string `json:"merchant_key"`
		DisplayName         string `json:"display_name"`
		DuplicateCheckLevel string `json:"duplicate_check_level"`
		Notes               string `json:"notes"`
	}
	if err := read(r, &req); err != nil {
		return nil, err
	}
	display := strings.TrimSpace(req.DisplayName)
	key := normalizeMerchantKey(req.MerchantKey)
	if key == "" {
		key = normalizeMerchantKey(display)
	}
	if display == "" {
		display = key
	}
	if key == "" {
		return nil, msgErr{code: 400, msg: "merchant name is required"}
	}
	level := strings.ToLower(strings.TrimSpace(req.DuplicateCheckLevel))
	if level == "" {
		level = "normal"
	}
	if !validDuplicateCheckLevel(level) {
		return nil, msgErr{code: 400, msg: "duplicate_check_level must be one of: strict, normal, relaxed, off"}
	}
	notes := strings.TrimSpace(req.Notes)
	if len(notes) > 2000 {
		notes = notes[:2000]
	}

	return s.one(r.Context(), `
		INSERT INTO finance_merchant_profiles (merchant_key, display_name, duplicate_check_level, notes, updated_at)
		VALUES ($1, $2, $3, $4, now())
		ON CONFLICT (merchant_key) DO UPDATE SET
			display_name = EXCLUDED.display_name,
			duplicate_check_level = EXCLUDED.duplicate_check_level,
			notes = EXCLUDED.notes,
			updated_at = now()
		RETURNING to_jsonb(finance_merchant_profiles)
	`, key, display, level, notes)
}
