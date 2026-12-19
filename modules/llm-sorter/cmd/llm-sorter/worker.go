package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/llm-sorter/internal/llm"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

func (s *service) consume(ctx context.Context) {
	for ctx.Err() == nil {
		sub, err := s.js.PullSubscribe(sdk.SubjectMailReceived, "llm-sorter", nats.BindStream(sdk.StreamName), nats.AckExplicit(), nats.AckWait(3*time.Minute), nats.MaxDeliver(-1))
		if err == nil {
			s.ready.Store(true)
			for ctx.Err() == nil {
				msgs, fetchErr := sub.Fetch(1, nats.MaxWait(5*time.Second))
				if errors.Is(fetchErr, nats.ErrTimeout) {
					continue
				}
				if fetchErr != nil {
					err = fetchErr
					break
				}
				for _, msg := range msgs {
					if err := s.process(ctx, msg.Data); err != nil {
						s.retries.Add(1)
						delay := 5 * time.Second
						if meta, e := msg.Metadata(); e == nil {
							delay <<= min(meta.NumDelivered-1, 6)
						}
						log.Printf("retrying classification in %s: %v", delay, err)
						_ = msg.NakWithDelay(delay)
					} else {
						_ = msg.Ack()
						s.processed.Add(1)
					}
				}
			}
		}
		s.ready.Store(false)
		if ctx.Err() == nil {
			log.Printf("waiting for mail stream: %v", err)
			time.Sleep(3 * time.Second)
		}
	}
}

var mailClient = &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (s *service) process(ctx context.Context, data []byte) error {
	var env sdk.Envelope
	var mail sdk.MailReceivedEvent
	if json.Unmarshal(data, &env) != nil || env.Type != sdk.SubjectMailReceived || env.Source != "core.mail" || json.Unmarshal(env.Payload, &mail) != nil || uuid.Validate(mail.MessageID) != nil {
		log.Print("ignoring invalid mail event")
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, "GET", strings.TrimRight(s.mail, "/")+"/messages/"+mail.MessageID, nil)
	if err != nil {
		return err
	}
	resp, err := mailClient.Do(req)
	if err != nil {
		return errors.New("mail module unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return nil
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("mail HTTP %d", resp.StatusCode)
	}
	var detail struct {
		Plain string `json:"body_plain"`
		HTML  string `json:"body_html"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(&detail); err != nil {
		return errors.New("invalid mail response")
	}
	if detail.Plain == "" && detail.HTML == "" {
		detail.Plain = mail.Snippet
	}
	result, err := s.client().Classify(ctx, llm.Mail{Subject: mail.Subject, Body: detail.Plain, HTML: detail.HTML})
	if err != nil {
		return err
	}
	for _, event := range result.Events(mail.MessageID) {
		if event.Subject == sdk.SubjectMailSuspicious {
			if err := s.flagForReview(ctx, mail.MessageID); err != nil {
				return err
			}
		}
		if proposal, ok := event.Payload.(sdk.ApprovalRequestEvent); ok {
			if err := s.saveProposal(ctx, &proposal); err != nil {
				return err
			}
			event.Payload = proposal
		}
		id := uuid.NewSHA1(uuid.NameSpaceURL, []byte(event.Subject+"/"+mail.MessageID)).String()
		raw, err := sdk.NewEnvelope(id, event.Subject, "core.llm-sorter", event.Payload)
		if err != nil {
			return err
		}
		if _, err = s.js.Publish(event.Subject, raw, nats.MsgId(id), nats.Context(ctx)); err != nil {
			return err
		}
	}
	return nil
}

// Mail's PATCH replaces the entire label list. Append only the fixed review
// marker atomically to preserve concurrent user edits and ignore model labels.
func (s *service) flagForReview(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, `
		UPDATE mail_messages SET labels = array_append(labels, 'needs-review')
		WHERE id = $1 AND NOT ('needs-review' = ANY(labels))`, id)
	return err
}

// Core lists proposals from PostgreSQL. Replays must preserve the original decision and details.
func (s *service) saveProposal(ctx context.Context, proposal *sdk.ApprovalRequestEvent) error {
	return s.db.QueryRow(ctx, `
		INSERT INTO approvals(id,module_id,title,description,action_type,payload)
		VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO UPDATE SET id=excluded.id
		RETURNING title,description,payload`,
		proposal.ApprovalID, proposal.ModuleID, proposal.Title, proposal.Description, proposal.ActionType, proposal.Payload,
	).Scan(&proposal.Title, &proposal.Description, &proposal.Payload)
}
