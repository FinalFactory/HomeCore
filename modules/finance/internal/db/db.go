package db

import (
	"context"
	_ "embed"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

//go:embed migrations.sql
var SQL string

func Emit(ctx context.Context, tx pgx.Tx, subject string, data any) error {
	raw, err := sdk.NewEnvelope(uuid.NewString(), subject, "core.finance", data)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, "insert into finance_outbox(subject,envelope) values($1,$2)", subject, raw)
	return err
}

func Changed(ctx context.Context, tx pgx.Tx, id string, subject string) error {
	var e sdk.FinanceTxEvent
	var business bool
	err := tx.QueryRow(ctx, `select id,account_id,account_scope,booking_date::text,amount_cents,currency,business_relevance,coalesce(linked_transfer_tx_id::text,''),status,business from finance_entries where id=$1`, id).Scan(&e.TransactionID, &e.AccountID, &e.AccountScope, &e.BookingDate, &e.AmountCents, &e.Currency, &e.BusinessRelevance, &e.LinkedTransferTxID, &e.Status, &business)
	if err != nil {
		return err
	}
	if err = Emit(ctx, tx, subject, e); err == nil && business {
		err = Emit(ctx, tx, sdk.SubjectFinanceTxBusinessFlagged, e)
	}
	return err
}

func Publish(ctx context.Context, p *pgxpool.Pool, js nats.JetStreamContext) {
	for ctx.Err() == nil {
		err := pgx.BeginFunc(ctx, p, func(tx pgx.Tx) error {
			var id int64
			var subject string
			var raw json.RawMessage
			if err := tx.QueryRow(ctx, "select id,subject,envelope from finance_outbox order by id limit 1 for update").Scan(&id, &subject, &raw); err != nil {
				return err
			}
			var e sdk.Envelope
			if err := json.Unmarshal(raw, &e); err != nil {
				return err
			}
			if _, err := js.Publish(subject, raw, nats.MsgId(e.ID), nats.Context(ctx)); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, "delete from finance_outbox where id=$1", id)
			return err
		})
		if err != nil {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
			}
		}
	}
}
