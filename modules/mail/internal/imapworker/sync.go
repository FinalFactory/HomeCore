package imapworker

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var errMalformed = errors.New("malformed message")

// Persist both bounds so a reconnect part way through a backfill cannot
// silently turn the remaining historical messages into live notifications.
func (m *Manager) selectMailbox(ctx context.Context, a *Account, box *imap.SelectData) error {
	if box.UIDValidity == 0 {
		return errors.New("missing UIDVALIDITY")
	}
	days, err := strconv.Atoi(os.Getenv("MAIL_INITIAL_SYNC_DAYS"))
	if err != nil || days <= 0 {
		days = 30
	}
	return pgx.BeginFunc(ctx, m.db, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT last_uid,uidvalidity,COALESCE(backfill_until,0),initial_since FROM mail_accounts WHERE id=$1 FOR UPDATE`, a.ID).Scan(&a.LastUID, &a.UIDValidity, &a.BackfillUntil, &a.InitialSince); err != nil {
			return err
		}
		if a.UIDValidity == 0 {
			// Associate messages imported before UIDVALIDITY tracking with the current mailbox.
			if _, err := tx.Exec(ctx, `UPDATE mail_messages SET uidvalidity=$1 WHERE account_id=$2 AND folder='INBOX' AND uidvalidity=0`, int64(box.UIDValidity), a.ID); err != nil {
				return err
			}
		} else if a.UIDValidity == int64(box.UIDValidity) {
			return nil
		} else {
			a.LastUID = 0
		}
		a.UIDValidity = int64(box.UIDValidity)
		a.BackfillUntil = 0
		a.InitialSince = nil
		if a.LastUID == 0 {
			since := time.Now().UTC().AddDate(0, 0, -days)
			a.InitialSince = &since
			a.BackfillUntil = max(0, int64(box.UIDNext)-1)
		}
		_, err := tx.Exec(ctx, `UPDATE mail_accounts SET uidvalidity=$2,last_uid=$3,backfill_until=$4,initial_since=$5 WHERE id=$1`, a.ID, a.UIDValidity, a.LastUID, a.BackfillUntil, a.InitialSince)
		return err
	})
}

func (m *Manager) syncNewMessages(ctx context.Context, c *imapclient.Client, a *Account) error {
	var set imap.UIDSet
	// A bounded first search may have no matches. Keep older messages
	// outside subsequent incremental searches without claiming their ingestion.
	floor := a.LastUID
	if a.InitialSince == nil {
		floor = max(floor, a.BackfillUntil)
	}
	set.AddRange(imap.UID(floor+1), 0)
	criteria := &imap.SearchCriteria{UID: []imap.UIDSet{set}}
	if a.InitialSince != nil {
		criteria.Since = *a.InitialSince
	}
	result, err := c.UIDSearch(criteria, nil).Wait()
	if err != nil {
		return fmt.Errorf("UID SEARCH: %w", err)
	}
	uids := result.AllUIDs()
	slices.Sort(uids)
	// IMAP n:* can include the highest UID even when n exceeds it.
	uids = slices.DeleteFunc(uids, func(uid imap.UID) bool { return int64(uid) <= floor })
	if a.InitialSince != nil && a.BackfillUntil == 0 && len(uids) > 0 {
		a.BackfillUntil = int64(uids[len(uids)-1])
		if _, err = m.db.Exec(ctx, "UPDATE mail_accounts SET backfill_until=$1 WHERE id=$2", a.BackfillUntil, a.ID); err != nil {
			return err
		}
	}
	active := m.loadRules(ctx)
	opts := &imap.FetchOptions{UID: true, Flags: true, BodySection: []*imap.FetchItemBodySection{{Peek: true}}}
	for batch := range slices.Chunk(uids, 50) {
		cmd := c.Fetch(imap.UIDSetNum(batch...), opts)
		done := make(map[imap.UID]bool, len(batch))
		var failure error
		for item := cmd.Next(); item != nil; item = cmd.Next() {
			msg, err := item.Collect() // only this message's literals
			if err != nil {
				failure = err
				break
			}
			if !slices.Contains(batch, msg.UID) {
				continue
			}
			var raw []byte
			for _, part := range msg.BodySection {
				raw = part
				break
			}
			if len(raw) == 0 {
				err = errMalformed
			} else {
				err = m.ingestMessage(ctx, a, int64(msg.UID), raw, slices.Contains(msg.Flags, imap.FlagSeen), slices.Contains(msg.Flags, imap.FlagFlagged), active)
			}
			if err != nil {
				err = m.recordFailure(ctx, a, msg.UID, err)
			}
			if err != nil {
				failure = err
				break
			}
			done[msg.UID] = true
		}
		if err := cmd.Close(); err != nil {
			return err
		}
		// Servers can return FETCH responses out of order or expunge an item
		// after SEARCH. A missing UID must block the cursor until the next search.
		last := contiguous(a.LastUID, batch, done)
		if last > a.LastUID {
			if _, err := m.db.Exec(ctx, "UPDATE mail_accounts SET last_uid=$1 WHERE id=$2 AND uidvalidity=$3", last, a.ID, a.UIDValidity); err != nil {
				return err
			}
			a.LastUID = last
		}
		if failure != nil {
			return failure
		}
		if last != int64(batch[len(batch)-1]) {
			return errors.New("incomplete UID FETCH")
		}
	}
	_, err = m.db.Exec(ctx, `UPDATE mail_accounts SET last_sync_at=NOW(),last_error='',initial_since=NULL WHERE id=$1`, a.ID)
	if err == nil {
		a.InitialSince = nil
	}
	return err
}

func contiguous(last int64, batch []imap.UID, done map[imap.UID]bool) int64 {
	for _, uid := range batch {
		if !done[uid] {
			break
		}
		last = int64(uid)
	}
	return last
}

func (m *Manager) recordFailure(ctx context.Context, a *Account, uid imap.UID, cause error) error {
	// Never quarantine an outage or cancellation as a poison message.
	var pgErr *pgconn.PgError
	if !errors.Is(cause, errMalformed) && !(errors.As(cause, &pgErr) && len(pgErr.Code) >= 2 && pgErr.Code[:2] == "22") {
		return cause
	}
	var attempts int
	err := m.db.QueryRow(ctx, `INSERT INTO mail_ingest_failures(account_id,uidvalidity,imap_uid,attempts,last_error)
 VALUES($1,$2,$3,1,$4) ON CONFLICT(account_id,uidvalidity,imap_uid) DO UPDATE SET
 attempts=mail_ingest_failures.attempts+1,last_error=excluded.last_error,
 quarantined_at=CASE WHEN mail_ingest_failures.attempts>=2 THEN NOW() END RETURNING attempts`,
		a.ID, a.UIDValidity, int64(uid), sdk.TruncateRunes(cause.Error(), 500)).Scan(&attempts)
	if err != nil {
		return err
	}
	if attempts < 3 {
		return cause
	}
	log.Printf("quarantined account %s UID %d after %d attempts", a.ID, uid, attempts)
	return nil
}
