package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/nats-io/nats.go"
)

func approvedID(data []byte) string {
	var event sdk.Envelope
	var resolution struct {
		ID       string `json:"approval_id"`
		Decision string `json:"decision"`
	}
	if json.Unmarshal(data, &event) != nil || event.Source != "core" || event.Type != sdk.SubjectApprovalResolved || json.Unmarshal(event.Payload, &resolution) != nil || resolution.Decision != "approved" {
		return ""
	}
	return resolution.ID
}

// A resolution is a notification, never authority to supply new event details.
func (s Server) ApplyApproval(ctx context.Context, data []byte) error {
	id := approvedID(data)
	if id == "" {
		return nil
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var raw []byte
		err := tx.QueryRow(ctx, `SELECT payload FROM approvals WHERE id=$1 AND status='approved'
 AND action_type='calendar.create_event' FOR SHARE`, id).Scan(&raw)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var c changes
		if json.Unmarshal(raw, &c) != nil {
			return errInvalid
		}
		e, valid := newEvent(c)
		if !valid {
			return errInvalid
		}
		tag, err := tx.Exec(ctx, `INSERT INTO calendar_applied_approvals VALUES($1) ON CONFLICT DO NOTHING`, id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return insert(ctx, tx, &e)
	})
}

func (s Server) Subscribe(ctx context.Context, js nats.JetStreamContext) {
	for ctx.Err() == nil {
		sub, err := js.PullSubscribe(sdk.SubjectApprovalResolved, "calendar-approvals", nats.BindStream(sdk.StreamName), nats.AckExplicit(), nats.AckWait(time.Minute))
		if err == nil {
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
					if err := s.ApplyApproval(ctx, msg.Data); errors.Is(err, errInvalid) {
						log.Print("invalid calendar proposal")
						_ = msg.Term()
					} else if err != nil {
						log.Printf("retrying calendar approval: %v", err)
						_ = msg.NakWithDelay(15 * time.Second)
					} else {
						_ = msg.Ack()
					}
				}
			}
		}
		if ctx.Err() == nil {
			log.Printf("waiting for approval stream: %v", err)
			time.Sleep(3 * time.Second)
		}
	}
}
