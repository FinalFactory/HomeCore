package server

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

func decodeApproval(raw []byte) (sdk.ApprovalRequestEvent, error) {
	var env sdk.Envelope
	var a sdk.ApprovalRequestEvent
	if json.Unmarshal(raw, &env) != nil || env.Type != sdk.SubjectApprovalCreated ||
		json.Unmarshal(env.Payload, &a) != nil || a.ApprovalID == "" || a.ModuleID == "" ||
		a.ModuleID != env.Source || a.Title == "" || a.ActionType == "" {
		return a, errors.New("invalid approval envelope")
	}
	if len(a.Payload) == 0 {
		a.Payload = json.RawMessage("{}")
	}
	return a, nil
}

func (s *Server) Start(ctx context.Context) error {
	if err := s.skinMgr.Load(ctx, s.cfg.SkinsDir); err != nil {
		return err
	}
	_, err := s.bus.JS.Subscribe(sdk.SubjectApprovalCreated, func(msg *nats.Msg) {
		a, err := decodeApproval(msg.Data)
		if err != nil {
			log.Print(err)
			_ = msg.Term()
			return
		}
		work, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		_, err = s.db.Exec(work, `INSERT INTO approvals(id,module_id,title,description,action_type,payload)
 VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT(id) DO NOTHING`, a.ApprovalID, a.ModuleID, a.Title, a.Description, a.ActionType, a.Payload)
		if err != nil {
			log.Printf("persist approval: %v", err)
			_ = msg.NakWithDelay(5 * time.Second)
			return
		}
		// Notify only after commit so a client refresh always sees the new row.
		// A module may have already inserted the same proposal.
		var status string
		if err := s.db.QueryRow(work, "SELECT status FROM approvals WHERE id=$1", a.ApprovalID).Scan(&status); err != nil {
			log.Printf("read approval status: %v", err)
			_ = msg.NakWithDelay(5 * time.Second)
			return
		}
		if status == "pending" {
			s.wsHub.Broadcast(msg.Subject, msg.Data)
		}
		_ = msg.Ack()
	}, nats.Durable("core-approvals"), nats.ManualAck(), nats.AckExplicit())
	if err == nil {
		go s.modMgr.PollHealth(ctx)
		go s.modMgr.RunAutoUpdateChecker(ctx)
		go s.authSvc.CleanupSessions(ctx)
	}
	return err
}
