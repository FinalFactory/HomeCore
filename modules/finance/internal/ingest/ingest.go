package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/finalfactory/finalcloud/modules/finance/internal/db"
	sdk "github.com/finalfactory/finalcloud/sdk/go"
	"github.com/jackc/pgx/v5"
)

type Entry struct {
	Reference        string `json:"bank_reference"`
	Status           string `json:"status"`
	Date             string `json:"booking_date"`
	ValueDate        string `json:"value_date"`
	Amount           int64  `json:"amount_cents"`
	Currency         string `json:"currency"`
	Original         *int64 `json:"original_amount_cents"`
	OriginalCurrency string `json:"original_currency"`
	Rate             string `json:"fx_rate"`
	Fee              *int64 `json:"fee_cents"`
	Name             string `json:"counterparty_name"`
	IBAN             string `json:"counterparty_iban"`
	BIC              string `json:"counterparty_bic"`
	Purpose          string `json:"purpose"`
}

type Account struct {
	ID       string  `json:"external_id"`
	IBAN     string  `json:"iban"`
	BIC      string  `json:"bic"`
	Currency string  `json:"currency"`
	Balance  *int64  `json:"balance_cents"`
	Entries  []Entry `json:"transactions"`
}

type Report struct {
	Inserted   int `json:"inserted"`
	Duplicates int `json:"duplicates"`
	Settled    int `json:"settled"`
}

var iso = regexp.MustCompile("^[A-Z]{3}$")

func IBAN(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), "")) }

// Apply serializes statement writers so two simultaneous imports cannot claim
// the same pending row or opposite transfer. Preview uses the same transaction
// and rolls it back, including events and intra-file matches.
func Apply(ctx context.Context, tx pgx.Tx, account string, entries []Entry) (Report, error) {
	var r Report
	if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(810085)"); err != nil {
		return r, err
	}
	var currency string
	if err := tx.QueryRow(ctx, "select currency from finance_accounts where id=$1 and not archived for update", account).Scan(&currency); err != nil {
		return r, err
	}
	for _, e := range entries {
		if e.Status == "" {
			e.Status = "booked"
		}
		if e.Currency == "" {
			e.Currency = currency
		}
		if _, err := time.Parse(time.DateOnly, e.Date); err != nil || !iso.MatchString(e.Currency) || e.Currency != currency {
			return r, errors.New("invalid booking date or account currency")
		}
		e.Purpose = sdk.CleanUTF8(e.Purpose)
		e.Name = sdk.CleanUTF8(e.Name)
		e.IBAN = IBAN(e.IBAN)
		e.Reference = strings.TrimSpace(e.Reference)
		switch strings.ToUpper(e.Reference) {
		case "NOTPROVIDED", "NONREF", "NOT PROVIDED", "N/A":
			e.Reference = ""
		}
		key, _ := json.Marshal([]any{e.Reference, e.Date, e.Amount, e.Currency, e.Name, e.IBAN, e.Purpose})
		fingerprint := fmt.Sprintf("%x", sha256.Sum256(key))
		var id, status string
		err := tx.QueryRow(ctx, `select id,status from finance_transactions where account_id=$1 and
 (fingerprint=$2 or ($3::text<>'' and bank_reference=$3) or
 (status='pending' and $4='booked' and amount_cents=$5 and currency=$6 and abs(booking_date-$7::text::date)<=10))
 order by (fingerprint=$2) desc,(bank_reference=$3) desc nulls last,abs(booking_date-$7::text::date),id limit 1 for update`, account, fingerprint, e.Reference, e.Status, e.Amount, e.Currency, e.Date).Scan(&id, &status)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return r, err
		}
		if id != "" && (status != "pending" || e.Status != "booked") {
			r.Duplicates++
			continue
		}
		raw, err := json.Marshal(e)
		if err != nil {
			return r, err
		}
		subject := sdk.SubjectFinanceTxIngested
		if id != "" {
			subject = sdk.SubjectFinanceTxUpdated
			r.Settled++
		} else {
			r.Inserted++
		}
		err = tx.QueryRow(ctx, `insert into finance_transactions(id,account_id,fingerprint,bank_reference,status,booking_date,value_date,amount_cents,currency,original_amount_cents,original_currency,fx_rate,fee_cents,counterparty_name,counterparty_iban,counterparty_bic,purpose,raw_payload)
 values(coalesce(nullif($1,'')::uuid,gen_random_uuid()),$2,$3,nullif($4,''),$5,$6::text::date,nullif($7,'')::date,$8,$9,$10,nullif($11,''),nullif($12,'')::numeric,$13,$14,$15,$16,$17,$18)
 on conflict(id) do update set (fingerprint,bank_reference,status,booking_date,value_date,amount_cents,currency,original_amount_cents,original_currency,fx_rate,fee_cents,counterparty_name,counterparty_iban,counterparty_bic,purpose,raw_payload,updated_at)=
 (excluded.fingerprint,excluded.bank_reference,'booked',excluded.booking_date,excluded.value_date,excluded.amount_cents,excluded.currency,excluded.original_amount_cents,excluded.original_currency,excluded.fx_rate,excluded.fee_cents,excluded.counterparty_name,excluded.counterparty_iban,excluded.counterparty_bic,excluded.purpose,excluded.raw_payload,clock_timestamp()) returning id`, id, account, fingerprint, e.Reference, e.Status, e.Date, e.ValueDate, e.Amount, e.Currency, e.Original, e.OriginalCurrency, e.Rate, e.Fee, e.Name, e.IBAN, e.BIC, e.Purpose, raw).Scan(&id)
		if err != nil {
			return r, err
		}
		if e.Status == "booked" {
			if _, err = tx.Exec(ctx, `update finance_accounts set current_balance_cents=current_balance_cents+$2::bigint+coalesce($3::bigint,0),balance_updated_at=now() where id=$1`, account, e.Amount, e.Fee); err != nil {
				return r, err
			}
			if err = link(ctx, tx, id); err != nil {
				return r, err
			}
		}
		if err = db.Changed(ctx, tx, id, subject); err != nil {
			return r, err
		}
	}
	return r, nil
}

func link(ctx context.Context, tx pgx.Tx, id string) error {
	var other, rel string
	err := tx.QueryRow(ctx, `select y.id,case when (a.scope,b.scope) in (('private','business'),('business','private'))
 then case when (a.scope='private')=(x.amount_cents<0) then 'privateinlage' else 'privatentnahme' end else '' end
 from finance_transactions x join finance_accounts a on a.id=x.account_id
 join finance_transactions y on y.account_id<>x.account_id and y.amount_cents=-x.amount_cents and y.currency=x.currency
 and y.booking_date between x.booking_date-3 and x.booking_date+3
 join finance_accounts b on b.id=y.account_id
 where x.id=$1 and y.status='booked' and y.linked_transfer_tx_id is null and x.amount_cents<>0
 and ((nullif(a.iban,'')=y.counterparty_iban) or (nullif(b.iban,'')=x.counterparty_iban))
 order by abs(y.booking_date-x.booking_date),y.id limit 1 for update of y`, id).Scan(&other, &rel)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `update finance_transactions set linked_transfer_tx_id=case id when $1::uuid then $2::uuid else $1::uuid end,
 business_relevance=case when llm_status='manual_override' or $3='' then business_relevance else $3 end,
 llm_status=case when llm_status='manual_override' then llm_status else 'skipped' end, updated_at=clock_timestamp() where id in ($1,$2)`, id, other, rel)
	if err != nil {
		return err
	}
	return db.Changed(ctx, tx, other, sdk.SubjectFinanceTxUpdated)
}
