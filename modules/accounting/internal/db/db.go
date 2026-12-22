package db

import (
	"context"
	_ "embed"
	"encoding/json"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations.sql
var Migration string

type Query interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
	QueryRow(context.Context, string, ...any) pgx.Row
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

func Serial(ctx context.Context, p *pgxpool.Pool, f func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, p, func(t pgx.Tx) error {
		if _, err := t.Exec(ctx, "SELECT pg_advisory_xact_lock(8086)"); err != nil {
			return err
		}
		return f(t)
	})
}

func Log(ctx context.Context, q Query, actor, action, kind, id string, diff any) error {
	raw, e := json.Marshal(diff)
	if e != nil {
		return e
	}
	_, e = q.Exec(ctx, "insert into acc.audit_log(actor,action,target_type,target_id,details_json) values($1,$2,$3,$4,$5)", actor, action, kind, id, raw)
	return e
}

func List[T any](ctx context.Context, q Query, sql string, args ...any) ([]T, error) {
	r, e := q.Query(ctx, sql, args...)
	if e != nil {
		return nil, e
	}
	return pgx.CollectRows(r, pgx.RowTo[T])
}
