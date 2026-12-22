package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/finance/internal/db"
	"github.com/homecore/homecore/modules/finance/internal/fints"
	"github.com/homecore/homecore/modules/finance/internal/importer"
	"github.com/homecore/homecore/modules/finance/internal/ingest"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

var resources = map[string]string{
	"accounts":   "name iban bic currency account_type scope current_balance_cents color archived",
	"categories": "name parent_id scope icon color default_euer_hint monthly_budget_cents currency",
	"rules":      "counterparty_iban substring normalized_merchant category_id tags business_relevance business_share_bps priority",
	"recurring":  "account_id name frequency expected_amount_cents currency next_due confirmed price_change",
}

func (s Server) resource(r *http.Request) (any, error) {
	table := strings.Split(r.Pattern, "/")[1]
	id := r.PathValue("id")
	ctx := r.Context()
	if _, ok := resources[table]; !ok {
		return nil, bad
	}
	switch r.Method {
	case "GET":
		if id != "" {
			return s.one(ctx, "select to_jsonb(t) from finance_"+table+" t where id=$1", id)
		}
		return s.one(ctx, "select coalesce(json_agg(t order by id),'[]') from finance_"+table+" t")
	case "DELETE":
		return s.one(ctx, "delete from finance_"+table+" where id=$1 returning json_build_object('id',id)", id)
	}
	return s.write(r, table, resources[table], "", nil)
}

// The column list is server-owned. jsonb_populate_record uses PostgreSQL's native
// UUID, date, int64 and array parsers. Omitted fields retain defaults on insert.
func (s Server) write(r *http.Request, table, allowed, extra string, after func(pgx.Tx) error) (any, error) {
	var v map[string]json.RawMessage
	if read(r, &v) != nil || len(v) == 0 {
		return nil, bad
	}
	var columns, values, assign []string
	for k := range v {
		if !slices.Contains(strings.Fields(allowed), k) {
			return nil, bad
		}
		if k == "iban" || k == "counterparty_iban" {
			var iban string
			if json.Unmarshal(v[k], &iban) != nil {
				return nil, bad
			}
			v[k], _ = json.Marshal(ingest.IBAN(iban))
		}
		columns = append(columns, k)
		values = append(values, "input."+k)
		assign = append(assign, k+"=input."+k)
	}
	id := r.PathValue("id")
	ctx := r.Context()
	target := "finance_" + table
	sql := "with input as (select * from jsonb_populate_record(null::" + target + ",$1::jsonb)) "
	args := []any{v}
	if r.Method == "POST" {
		sql += "insert into " + target + " (" + strings.Join(columns, ",") + ") select " + strings.Join(values, ",") + " from input returning to_jsonb(" + target + ")"
	} else {
		sql += "update " + target + " t set " + strings.Join(assign, ",") + extra + " from input where t.id=$2 returning to_jsonb(t)"
		args = append(args, id)
	}
	var out json.RawMessage
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, sql, args...).Scan(&out); err != nil {
			return err
		}
		if table == "accounts" && id != "" && v["scope"] != nil {
			rows, err := tx.Query(ctx, "update finance_transactions set updated_at=clock_timestamp() where account_id=$1 returning id", id)
			if err != nil {
				return err
			}
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err != nil {
				return err
			}
			for _, txid := range ids {
				if err = db.Changed(ctx, tx, txid, sdk.SubjectFinanceTxUpdated); err != nil {
					return err
				}
			}
		}
		if after != nil {
			return after(tx)
		}
		return nil
	})
	return out, err
}

const publicConnections = `select id,kind,name,institution_blz,fints_url,fints_product_id,tan_mechanism,status,default_scope,consecutive_auth_failures,last_sync_at,last_error,created_at,sync_token is not null as syncing from finance_connections`

func (s Server) connections(r *http.Request) (any, error) {
	if id := r.PathValue("id"); id != "" {
		return s.one(r.Context(), "select to_jsonb(t) from ("+publicConnections+") t where id=$1", id)
	}
	return s.one(r.Context(), "select coalesce(json_agg(t order by created_at),'[]') from ("+publicConnections+") t")
}

func (s Server) remove(r *http.Request) (any, error) {
	return s.one(r.Context(), "delete from finance_connections where id=$1 and sync_token is null returning json_build_object('id',id)", r.PathValue("id"))
}

func (s Server) configure(r *http.Request) (any, error) {
	var v struct {
		fints.Credentials
		Kind      string `json:"kind"`
		Name      string `json:"name"`
		Scope     string `json:"scope"`
		BLZ       string `json:"institution_blz"`
		URL       string `json:"fints_url"`
		Product   string `json:"fints_product_id"`
		Mechanism string `json:"tan_mechanism"`
	}
	if read(r, &v) != nil {
		return nil, bad
	}
	if v.Scope == "" {
		v.Scope = "private"
	}
	switch v.Kind {
	case "fints":
		if v.URL == "" {
			v.URL = fints.Lookup(v.BLZ).URL
		}
		u, err := url.Parse(v.URL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Port() != "" && u.Port() != "443" || !regexp.MustCompile("^[0-9]{8}$").MatchString(v.BLZ) || v.Product == "" || v.Login == "" || v.PIN == "" {
			return nil, bad
		}
	case "paypal":
		if v.ClientID == "" || v.Secret == "" {
			return nil, bad
		}
	case "csv_manual", "mor_api":
	default:
		return nil, bad
	}
	raw, err := json.Marshal(v.Credentials)
	if err != nil {
		return nil, bad
	}
	encrypted, err := s.Box.Encrypt(string(raw))
	if err != nil {
		return nil, err
	}
	args := []any{v.Name, v.Kind, v.Scope, v.BLZ, v.URL, v.Product, v.Mechanism, encrypted}
	q := `insert into finance_connections(name,kind,default_scope,institution_blz,fints_url,fints_product_id,tan_mechanism,encrypted_credentials) values($1,$2,$3,$4,$5,$6,$7,$8) returning id`
	if id := r.PathValue("id"); id != "" {
		args = append(args, id)
		q = `update finance_connections set name=$1,default_scope=$3,institution_blz=$4,fints_url=$5,fints_product_id=$6,tan_mechanism=$7,encrypted_credentials=$8,status='active',last_error=null,consecutive_auth_failures=0,encrypted_state_blob=null,sync_started_at=null where id=$9 and kind=$2 and sync_token is null returning id`
	}
	return s.one(r.Context(), "with saved as ("+q+"), clear as (delete from finance_tan_sessions where connection_id in(select id from saved)) select json_build_object('id',id) from saved", args...)
}

func (s Server) sync(r *http.Request) (any, error) {
	status, err := s.Sync(r.Context(), r.PathValue("id"), r.PathValue("session"))
	return object{"status": status}, err
}

func (s Server) statement(r *http.Request) (any, error) {
	var v struct {
		Account string           `json:"account_id"`
		Format  string           `json:"format"`
		Data    []byte           `json:"data"`
		Mapping importer.Columns `json:"mapping"`
	}
	if read(r, &v) != nil || len(v.Data) == 0 {
		return nil, bad
	}
	var entries []ingest.Entry
	ctx := r.Context()
	switch v.Format {
	case "mt940", "camt", "camt.053":
		action := strings.TrimSuffix(v.Format, ".053")
		sub, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		result, err := s.Runner.Run(sub, fints.Request{Action: action, Statement: v.Data})
		if err != nil || result.Failed {
			return nil, bad
		}
		entries = result.Transactions
	default:
		var err error
		entries, err = importer.CSV(v.Data, v.Format, v.Mapping)
		if err != nil {
			return nil, bad
		}
	}
	if len(entries) == 0 || len(entries) > 20000 {
		return nil, bad
	}
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	report, err := ingest.Apply(ctx, tx, v.Account, entries)
	if err != nil {
		return nil, err
	}
	if r.URL.Path == "/import/commit" {
		err = tx.Commit(ctx)
	}
	return object{"report": report, "sample": entries[:min(len(entries), 5)]}, err
}
