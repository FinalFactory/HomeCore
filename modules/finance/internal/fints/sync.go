package fints

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/homecore/homecore/modules/finance/internal/crypto"
	"github.com/homecore/homecore/modules/finance/internal/db"
	"github.com/homecore/homecore/modules/finance/internal/ingest"
	"github.com/homecore/homecore/modules/finance/internal/paypal"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct {
	Pool   *pgxpool.Pool
	Box    *crypto.Box
	Runner Runner
	PayPal paypal.Client
}

var ErrBlocked = errors.New("connection unavailable, locked or already syncing")

func (s *Service) Schedule(ctx context.Context, hours int) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		// Expired dialogs cannot be resumed. Interrupted requests require an explicit unlock.
		_, _ = s.Pool.Exec(ctx, `with expired as (delete from finance_tan_sessions t using finance_connections c where t.connection_id=c.id and c.sync_token is null and t.expires_at<=now() returning t.connection_id)
 update finance_connections set status='error',last_error='pushTAN expired' where id in(select connection_id from expired) and status='tan_required'`)
		_, _ = s.Pool.Exec(ctx, `update finance_connections set sync_token=null,status='auth_locked',last_error='Interrupted sync. Verify credentials before unlocking.' where sync_started_at<now()-interval '10 minutes' and sync_token is not null`)
		rows, err := s.Pool.Query(ctx, `select id from finance_connections where kind in ('fints','paypal') and status in ('active','error') and sync_token is null and (sync_started_at is null or sync_started_at<=now()-make_interval(hours=>$1))`, hours)
		if err == nil {
			ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
			if err == nil {
				for _, id := range ids {
					_, _ = s.Sync(ctx, id, "")
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) Sync(parent context.Context, id, session string) (string, error) {
	var r Request
	var token, credentials, state, paused, kind string
	var last *time.Time
	// Claim in a separate committed statement before the first network call.
	// Even loss of the process or DB during login must never permit a blind retry.
	err := s.Pool.QueryRow(parent, `update finance_connections c set sync_token=gen_random_uuid(),sync_started_at=now()
 where id=coalesce(nullif($1,'')::uuid,(select connection_id from finance_tan_sessions where id=nullif($2,'')::uuid))
 and sync_token is null and kind in ('fints','paypal') and
 (($2='' and status in ('active','error')) or (status='tan_required' and exists(select from finance_tan_sessions where connection_id=c.id and id=nullif($2,'')::uuid and expires_at>now() and status='pending')))
 returning c.id,sync_token,kind,coalesce(institution_blz,''),coalesce(fints_url,''),coalesce(fints_product_id,''),coalesce(tan_mechanism,''),encrypted_credentials,coalesce(encrypted_state_blob,''),last_sync_at,coalesce((select encrypted_paused_blob from finance_tan_sessions where id=nullif($2,'')::uuid),'')`, id, session).Scan(&id, &token, &kind, &r.BLZ, &r.URL, &r.Product, &r.Mechanism, &credentials, &state, &last, &paused)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrBlocked
	}
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Minute)
	defer cancel()
	plain, err := s.Box.Decrypt(credentials)
	if err == nil {
		err = json.Unmarshal([]byte(plain), &r.Credentials)
	}
	if state != "" && err == nil {
		r.State, err = s.Box.Decrypt(state)
	}
	r.Action = "sync"
	if session != "" && err == nil {
		r.Action = "resume"
		r.Paused, err = s.Box.Decrypt(paused)
	}
	end := time.Now().UTC()
	start := end.AddDate(0, 0, -90)
	if last != nil {
		start = last.AddDate(0, 0, -5)
	}
	r.Start = start.Format(time.DateOnly)
	var result Result
	if err == nil {
		if kind == "paypal" {
			result.Accounts, err = s.PayPal.Sync(ctx, r.ClientID, r.Secret, start, end)
			result.AuthError = errors.Is(err, paypal.ErrAuth)
		} else {
			result, err = s.Runner.Run(ctx, r)
			if err != nil {
				result.AuthError = true
			}
		}
	}
	result.Failed = result.Failed || err != nil
	save, cancelSave := context.WithTimeout(context.Background(), time.Minute)
	defer cancelSave()
	status := "active"
	err = pgx.BeginFunc(save, s.Pool, func(tx pgx.Tx) error {
		var name, scope string
		if err := tx.QueryRow(save, "select name,default_scope from finance_connections where id=$1 and sync_token=$2 for update", id, token).Scan(&name, &scope); err != nil {
			return err
		}
		if result.State != "" {
			v, err := s.Box.Encrypt(result.State)
			if err != nil {
				return err
			}
			state = v
		}
		if _, err := tx.Exec(save, "delete from finance_tan_sessions where connection_id=$1", id); err != nil {
			return err
		}
		var reason, subject, link string
		payload := map[string]string{"connection_id": id}
		switch {
		case result.AuthError:
			status = "auth_locked"
			reason = "Login rejected or unconfirmed. Verify credentials and unlock."
		case result.Failed || result.Paused != "" && !result.Decoupled:
			status = "error"
			reason = "Sync failed. Check connection settings."
		case result.Paused != "":
			status = "tan_required"
			subject = sdk.SubjectFinanceSyncTanRequired
			blob, err := s.Box.Encrypt(result.Paused)
			if err != nil {
				return err
			}
			var sid string
			if err = tx.QueryRow(save, `insert into finance_tan_sessions(connection_id,encrypted_paused_blob,challenge_text,decoupled) values($1,$2,$3,true) returning id`, id, blob, sdk.TruncateRunes(result.Challenge, 2000)).Scan(&sid); err != nil {
				return err
			}
			payload["session_id"] = sid
			link = "homecore://finance/tan/" + sid
		default:
			// Preserve client state even when a malformed statement rolls back ingestion.
			if err := pgx.BeginFunc(save, tx, func(batch pgx.Tx) error {
				for _, a := range result.Accounts {
					acctType := "checking"
					if kind == "paypal" {
						acctType = kind
					}
					var account string
					if a.ID == "" {
						return errors.New("missing external ID")
					}
					err := batch.QueryRow(save, `insert into finance_accounts(connection_id,external_id,name,iban,bic,currency,account_type,scope)
 values($1,$2,$3,$4,$5,$6,$7,$8) on conflict(connection_id,external_id) do update set bic=excluded.bic returning id`, id, a.ID, name+" · "+a.ID, ingest.IBAN(a.IBAN), a.BIC, a.Currency, acctType, scope).Scan(&account)
					if err != nil {
						return err
					}
					if _, err = ingest.Apply(save, batch, account, a.Entries); err != nil {
						return err
					}
					if a.Balance != nil {
						if _, err = batch.Exec(save, "update finance_accounts set current_balance_cents=$2,balance_updated_at=now() where id=$1", account, a.Balance); err != nil {
							return err
						}
					}
				}
				return nil
			}); err != nil {
				status = "error"
				reason = "Statement import failed"
			}
		}
		if reason != "" {
			subject = sdk.SubjectFinanceSyncError
			link = "homecore://finance/connections"
			payload["status"] = status
		}
		if subject != "" {
			if err := db.Emit(save, tx, subject, payload); err != nil {
				return err
			}
			body := reason
			if body == "" {
				body = "Sparkasse pushTAN benötigt — Bitte in der pushTAN-App freigeben"
			}
			if err := db.Emit(save, tx, sdk.SubjectNotifyPush, sdk.PushNotificationEvent{ModuleID: "core.finance", Title: "Finance Hub", Body: body, Priority: "high", DeepLink: link}); err != nil {
				return err
			}
		}
		_, err := tx.Exec(save, `update finance_connections set sync_token=null,status=$2,encrypted_state_blob=nullif($3,''),last_error=nullif($4,''),
 last_sync_at=case when $2='active' then now() else last_sync_at end,
 consecutive_auth_failures=case when $2='auth_locked' then consecutive_auth_failures+1 when $2='active' then 0 else consecutive_auth_failures end where id=$1`, id, status, state, reason)
		return err
	})
	return status, err
}
