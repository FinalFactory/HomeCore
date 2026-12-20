package imapworker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	"github.com/google/uuid"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"
)

// A committed INBOX row is the outbox. Wake immediately on insert and
// retry after outages, restarts or a lost publish acknowledgement.
func (m *Manager) publishLoop(ctx context.Context) {
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for ctx.Err() == nil {
		count, err := m.publishPending(ctx)
		if err != nil {
			log.Printf("mail publish: %v", err)
		} else if count == 50 {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-m.wake:
		}
	}
}

func (m *Manager) publishPending(ctx context.Context) (int, error) {
	rows, err := m.db.Query(ctx, `SELECT m.id,m.account_id,a.email_address,m.from_addr,m.to_addrs,m.subject,m.snippet,m.has_attachments,m.labels,m.backfill,m.received_at
 FROM mail_messages m JOIN mail_accounts a ON m.account_id=a.id
 WHERE m.folder='INBOX' AND m.published_at IS NULL ORDER BY m.created_at LIMIT 50`)
	if err != nil {
		return 0, err
	}
	events, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sdk.MailReceivedEvent])
	if err != nil {
		return 0, err
	}
	for _, e := range events {
		data, err := sdk.NewEnvelope(e.MessageID, sdk.SubjectMailReceived, "core.mail", e)
		if err != nil {
			return 0, err
		}
		if _, err = m.js.Publish(sdk.SubjectMailReceived, data, nats.MsgId(e.MessageID), nats.Context(ctx)); err != nil {
			return 0, err
		}
		if _, err = m.db.Exec(ctx, "UPDATE mail_messages SET published_at=NOW() WHERE id=$1", e.MessageID); err != nil {
			return 0, err
		}
	}
	return len(events), nil
}

var errInvalidEvent = errors.New("invalid enrichment")

func (m *Manager) applyEnrichment(ctx context.Context, subject string, data []byte) error {
	var env sdk.Envelope
	var e sdk.MailEnrichedEvent
	if json.Unmarshal(data, &env) != nil || env.Source != "core.llm-sorter" || env.Type != subject ||
		(subject != sdk.SubjectMailEnriched && subject != sdk.SubjectMailSuspicious) ||
		json.Unmarshal(env.Payload, &e) != nil || uuid.Validate(e.MessageID) != nil {
		return errInvalidEvent
	}
	suspicious := e.PossiblePromptInjection || subject == sdk.SubjectMailSuspicious
	for i := range e.Labels {
		e.Labels[i] = sdk.CleanUTF8(e.Labels[i])
	}
	_, err := m.db.Exec(ctx, `UPDATE mail_messages SET llm_category=$2,llm_summary=$3,llm_extracted=$4,llm_labels=COALESCE($9::text[],'{}'),
 possible_prompt_injection=possible_prompt_injection OR $5,llm_provider=$6,llm_model=$7,enriched_at=NOW(),
 labels=CASE WHEN $5 AND NOT ('needs-review'=ANY(labels)) THEN array_append(labels,'needs-review') ELSE labels END
 WHERE id=$1 AND ($8='' OR account_id=$8)`, e.MessageID, sdk.CleanUTF8(e.Category), sdk.CleanUTF8(e.Summary), e.Extracted, suspicious, sdk.CleanUTF8(e.Provider), sdk.CleanUTF8(e.Model), e.AccountID, e.Labels)
	return err
}

func (m *Manager) consumeEnrichment(ctx context.Context) {
	for ctx.Err() == nil {
		sub, err := m.js.PullSubscribe("", "mail-enrichment", nats.BindStream(sdk.StreamName), nats.ConsumerFilterSubjects(sdk.SubjectMailEnriched, sdk.SubjectMailSuspicious), nats.AckExplicit())
		if err == nil {
			for ctx.Err() == nil {
				msgs, fetchErr := sub.Fetch(1, nats.MaxWait(time.Second))
				if errors.Is(fetchErr, nats.ErrTimeout) {
					continue
				}
				if fetchErr != nil {
					err = fetchErr
					break
				}
				for _, msg := range msgs {
					if err := m.applyEnrichment(ctx, msg.Subject, msg.Data); errors.Is(err, errInvalidEvent) {
						_ = msg.Term()
					} else if err != nil {
						log.Printf("mail enrichment: %v", err)
						_ = msg.NakWithDelay(15 * time.Second)
					} else {
						_ = msg.Ack()
					}
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		log.Printf("waiting for enrichment stream: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}
