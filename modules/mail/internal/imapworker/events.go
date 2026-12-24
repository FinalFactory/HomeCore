package imapworker

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/mail/internal/rules"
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
	category := strings.ToLower(strings.TrimSpace(sdk.CleanUTF8(e.Category)))
	cleanLabels := make([]string, 0, len(e.Labels))
	for _, lbl := range e.Labels {
		s := strings.TrimSpace(sdk.CleanUTF8(lbl))
		if s == "" || strings.Contains(s, "=") || strings.Contains(strings.ToLower(s), "prompt_injection") {
			continue
		}
		cleanLabels = append(cleanLabels, s)
	}
	autoLabel := ""
	if category != "" && category != "other" {
		autoLabel = category
	}

	var accountEmail, fromAddr, toAddrsText, msgSubject, bodyPlain string
	var hasAttachments bool
	var currentLabels []string
	err := m.db.QueryRow(ctx, `
		UPDATE mail_messages m SET
			llm_category=$2,
			llm_summary=$3,
			llm_extracted=$4,
			llm_labels=COALESCE($9::text[],'{}'),
			possible_prompt_injection=possible_prompt_injection OR $5,
			llm_provider=$6,
			llm_model=$7,
			enriched_at=NOW(),
			labels=(
				SELECT COALESCE(array_agg(DISTINCT l ORDER BY l), '{}')
				FROM unnest(
					m.labels
					|| CASE WHEN $10 <> '' THEN ARRAY[$10::text] ELSE '{}'::text[] END
					|| CASE WHEN $5 THEN ARRAY['needs-review'::text] ELSE '{}'::text[] END
				) AS l
				WHERE l IS NOT NULL AND l <> ''
			)
		FROM mail_accounts a
		WHERE m.account_id = a.id AND m.id=$1 AND ($8='' OR m.account_id=$8)
		RETURNING a.email_address, m.from_addr, m.to_addrs_text, m.subject, m.body_plain, m.has_attachments, m.labels
	`, e.MessageID, category, sdk.CleanUTF8(e.Summary), e.Extracted, suspicious, sdk.CleanUTF8(e.Provider), sdk.CleanUTF8(e.Model), e.AccountID, cleanLabels, autoLabel).Scan(
		&accountEmail, &fromAddr, &toAddrsText, &msgSubject, &bodyPlain, &hasAttachments, &currentLabels,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	// Evaluate enabled rules that match on AI category, AI labels, or message labels.
	allRules := m.loadRules(ctx)
	var aiRules []rules.Rule
	for _, r := range allRules {
		if r.UsesAI() {
			aiRules = append(aiRules, r)
		}
	}
	if len(aiRules) > 0 {
		outcome := rules.Evaluate(aiRules, rules.MessageInput{
			AccountEmail:  accountEmail,
			From:          fromAddr,
			To:            toAddrsText,
			Subject:       msgSubject,
			Body:          bodyPlain,
			HasAttachment: hasAttachments,
			AICategory:    category,
			AILabels:      cleanLabels,
			Labels:        currentLabels,
		})
		if len(outcome.MatchedRules) > 0 {
			merged := append([]string(nil), currentLabels...)
			for _, l := range outcome.Labels {
				if l != "" && !slices.Contains(merged, l) {
					merged = append(merged, l)
				}
			}
			_, err = m.db.Exec(ctx, `
				UPDATE mail_messages SET
					labels = $2,
					is_read = is_read OR $3,
					is_starred = is_starred OR $4,
					is_archived = is_archived OR $5,
					is_spam = is_spam OR $6
				WHERE id = $1
			`, e.MessageID, merged, outcome.MarkRead, outcome.Star, outcome.Archive, outcome.MarkSpam)
			if err != nil {
				return err
			}
		}
	}

	if m.js != nil {
		if env, err := sdk.NewEnvelope(uuid.NewString(), "mail.updated", "core.mail", map[string]string{"message_id": e.MessageID}); err == nil {
			_, _ = m.js.Publish("mail.updated", env)
		}
	}
	return nil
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
