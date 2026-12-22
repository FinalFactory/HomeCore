package ledger

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/vault"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func Period(key string) (string, time.Time, time.Time, error) {
	var y, m int
	typ, n := "year", 12
	m = 1
	if !regexp.MustCompile("^[0-9]{4}(-Q[1-4]|-(0[1-9]|1[012]))?$").MatchString(key) {
		return "", time.Time{}, time.Time{}, errors.New("invalid period")
	}
	switch {
	case len(key) == 4:
		fmt.Sscanf(key, "%d", &y)
	case key[5] == 'Q':
		fmt.Sscanf(key, "%d-Q%d", &y, &m)
		m = m*3 - 2
		typ, n = "quarter", 3
	default:
		fmt.Sscanf(key, "%d-%d", &y, &m)
		typ, n = "month", 1
	}
	d := time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC)
	return typ, d, d.AddDate(0, n, 0), nil
}

type lock struct {
	ID, Key, Prev, Hash string
	Count               int
}
type item struct{ Row, Path, Hash string }

func digest(ctx context.Context, t pgx.Tx, v vault.Vault, prev string, start, end time.Time) (string, int, error) {
	rows, e := t.Query(ctx, `select (to_jsonb(b)-'period_lock_id')::text,coalesce(d.vault_rel_path,''),coalesce(d.sha256,'')
 from acc.bookings b left join acc.documents d on d.id=b.document_id
 where entry_type<>'draft' and ((payment_date>=$1 and payment_date<$2) or (vat_date>=$1 and vat_date<$2)
 or ($3 and euer_tax_year=$4)) order by journal_seq`, start, end, end.Year() != start.Year() && start.Month() == 1, start.Year())
	if e != nil {
		return "", 0, e
	}
	items, e := pgx.CollectRows(rows, pgx.RowToStructByPos[item])
	if e != nil {
		return "", 0, e
	}
	h := sha256.New()
	fmt.Fprint(h, prev)
	for _, b := range items {
		fmt.Fprint(h, vault.Hash([]byte(b.Row)))
	}
	for _, b := range items {
		if b.Path != "" {
			if _, e = v.Read(b.Path, b.Hash); e != nil {
				return "", 0, e
			}
			fmt.Fprint(h, b.Hash)
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), len(items), nil
}

func chain(ctx context.Context, t pgx.Tx, v vault.Vault) (string, error) {
	if _, e := t.Exec(ctx, "SET LOCAL TIME ZONE 'UTC'"); e != nil {
		return "", e
	}
	r, e := t.Query(ctx, "select id,period_key,prev_hash,chain_hash,booking_count from acc.period_locks order by seq")
	if e != nil {
		return "", e
	}
	locks, e := pgx.CollectRows(r, pgx.RowToStructByPos[lock])
	if e != nil {
		return "", e
	}
	prev := fmt.Sprintf("%064d", 0)
	for _, l := range locks {
		_, s, end, e := Period(l.Key)
		if e != nil {
			return "", e
		}
		hash, n, e := digest(ctx, t, v, prev, s, end)
		if e != nil {
			return "", e
		}
		if l.Prev != prev || hash != l.Hash || n != l.Count {
			return "", fmt.Errorf("broken lock %s", l.Key)
		}
		prev = hash
	}
	return prev, nil
}

func Verify(ctx context.Context, p *pgxpool.Pool, v vault.Vault) (string, error) {
	var head string
	e := db.Serial(ctx, p, func(t pgx.Tx) error {
		var err error
		head, err = chain(ctx, t, v)
		if err != nil {
			return err
		}
		rows, err := t.Query(ctx, "select vault_rel_path,sha256 from acc.documents")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var rel, h string
			if err = rows.Scan(&rel, &h); err != nil {
				return err
			}
			if _, err = v.Read(rel, h); err != nil {
				return err
			}
		}
		return rows.Err()
	})
	return head, e
}

func Lock(ctx context.Context, p *pgxpool.Pool, v vault.Vault, key, actor string) error {
	typ, start, end, e := Period(key)
	if e != nil {
		return e
	}
	return db.Serial(ctx, p, func(t pgx.Tx) error {
		prev, e := chain(ctx, t, v)
		if e != nil {
			return e
		}
		hash, n, e := digest(ctx, t, v, prev, start, end)
		if e != nil {
			return e
		}
		var id string
		if e = t.QueryRow(ctx, `insert into acc.period_locks(period_type,period_key,span,booking_count,prev_hash,chain_hash,locked_by) values($1,$2,daterange($3,$4),$5,$6,$7,$8) returning id`, typ, key, start, end, n, prev, hash, actor).Scan(&id); e != nil {
			return e
		}
		if _, e = t.Exec(ctx, `update acc.bookings set period_lock_id=$1 where period_lock_id is null and entry_type<>'draft' and
 ((payment_date>=$2 and payment_date<$3) or (vat_date>=$2 and vat_date<$3) or ($4 and euer_tax_year=$5))`, id, start, end, typ == "year", start.Year()); e != nil {
			return e
		}
		return db.Log(ctx, t, actor, "lock", "period", key, hash)
	})
}
