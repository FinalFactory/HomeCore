package db

import (
	"context"
	_ "embed"
	"fmt"

	"github.com/homecore/homecore/modules/mail/internal/crypto"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations.sql
var migrationsSQL string

func Connect(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("create pgx pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping postgres: %w", err)
	}
	if _, err := pool.Exec(ctx, migrationsSQL); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply mail migrations: %w", err)
	}
	return pool, nil
}

// MigrateCredentials rewraps pre-subkey passwords under the dedicated key.
// An unreadable row must never be overwritten.
func MigrateCredentials(ctx context.Context, pool *pgxpool.Pool, legacy, current *crypto.Box) error {
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id,password_enc FROM mail_accounts FOR UPDATE")
		if err != nil {
			return err
		}
		type credential struct{ ID, Encrypted string }
		accounts, err := pgx.CollectRows(rows, pgx.RowToStructByPos[credential])
		if err != nil {
			return err
		}
		for _, a := range accounts {
			if _, err := current.Decrypt(a.Encrypted); err == nil {
				continue
			}
			plain, err := legacy.Decrypt(a.Encrypted)
			if err != nil {
				return fmt.Errorf("cannot decrypt account %s", a.ID)
			}
			enc, err := current.Encrypt(plain)
			if err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, "UPDATE mail_accounts SET password_enc=$1 WHERE id=$2", enc, a.ID); err != nil {
				return err
			}
		}
		return nil
	})
}
