package assistant

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/vault"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
)

type Service struct {
	db      *pgxpool.Pool
	vault   *vault.Vault
	modules *modules.Manager
	bus     *nats.Conn
	busy    sync.Map
}

func New(db *pgxpool.Pool, v *vault.Vault, m *modules.Manager, bus *nats.Conn) *Service {
	return &Service{db: db, vault: v, modules: m, bus: bus}
}

func digest(args, preview any) string {
	// encoding/json sorts map keys. Decode with UseNumber throughout so large
	// integer amounts survive the PostgreSQL JSON round trip.
	b, err := json.Marshal(object{"arguments": args, "preview_payload": preview})
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256(b))
}

func (s *Service) requestConsent(ctx context.Context, u *auth.User, c Conversation, m Message, call Call, t tool) error {
	p, err := s.preview(ctx, u, t, call.Arguments, c.Provider)
	if err != nil {
		return err
	}
	id := uuid.NewString()
	hash := digest(call.Arguments, p.PreviewPayload)
	if hash == "" {
		return ErrInvalid
	}
	payload, err := json.Marshal(p.PreviewPayload)
	if err != nil {
		return ErrInvalid
	}
	_, err = s.db.Exec(ctx, `INSERT INTO assistant_tool_consents
 (id,conversation_id,message_id,user_id,module_id,tool_name,tool_call_id,risk_level,privacy_mode,privacy_badge,summary_text,preview_json,args_json,editable_fields_json,payload_sha256,tool_sha256,status)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,'pending')`,
		id, c.ID, m.ID, u.ID, t.ModuleID, t.Name, call.ID, t.RiskLevel, p.PrivacyMode, p.PrivacyBadge, p.SummaryText, payload, call.Arguments, append([]string{}, t.EditableFields...), hash, fingerprint(t))
	if err == nil && s.bus != nil {
		data, _ := sdk.NewEnvelope(uuid.NewString(), sdk.SubjectAssistantConsentRequired, "core", object{"user_id": u.ID, "conversation_id": c.ID, "consent_id": id})
		_ = s.bus.Publish(sdk.SubjectAssistantConsentRequired, data)
	}
	return err
}

func (s *Service) ApproveConsent(ctx context.Context, u *auth.User, id, hash string, edits object) (Conversation, error) {
	return s.resolve(ctx, u, id, true, hash, edits)
}
func (s *Service) DenyConsent(ctx context.Context, u *auth.User, id string) (Conversation, error) {
	return s.resolve(ctx, u, id, false, "", nil)
}

func (s *Service) resolve(ctx context.Context, u *auth.User, id string, approve bool, hash string, edits object) (Conversation, error) {
	if u == nil {
		return Conversation{}, ErrForbidden
	}
	row, err := readConsent(s.db.QueryRow(ctx, consents+" AND id=$2", u.ID, id))
	if err != nil || row.UserID != u.ID {
		return Conversation{}, ErrForbidden
	}
	if row.Status != "pending" {
		return Conversation{}, ErrConflict
	}
	if approve && subtle.ConstantTimeCompare([]byte(hash), []byte(row.SHA)) != 1 {
		return Conversation{}, ErrForbidden
	}
	if _, busy := s.busy.LoadOrStore(row.ConversationID, true); busy {
		return Conversation{}, ErrConflict
	}
	defer s.busy.Delete(row.ConversationID)
	c, err := s.Get(ctx, u, row.ConversationID)
	if err != nil {
		return c, err
	}
	if !approve {
		tag, err := s.db.Exec(ctx, `UPDATE assistant_tool_consents SET status='denied',resolved_at=now() WHERE id=$1 AND user_id=$2 AND status='pending' AND expires_at>now()`, id, u.ID)
		if err != nil {
			return c, err
		}
		if tag.RowsAffected() != 1 {
			return c, ErrConflict
		}
		// Cancel the rest of the batch too. No further provider or module calls.
		if err = s.cancelBatch(ctx, &c, "User denied the request. Do not retry."); err != nil {
			return c, err
		}
		return s.Get(ctx, u, c.ID)
	}
	provider, cfg, err := s.provider(ctx, c)
	if err != nil {
		return c, err
	}
	registry := s.discover(ctx, u)
	t, ok := registry[row.ToolName]
	if !ok || t.ModuleID != row.ModuleID || fingerprint(t) != row.ToolSHA || digest(row.Args, row.Preview) != row.SHA {
		return c, ErrForbidden
	}
	args := maps.Clone(row.Args)
	if edits != nil {
		if len(t.EditableFields) == 0 {
			return c, ErrForbidden
		}
		for k, v := range edits {
			if !slices.Contains(t.EditableFields, k) || !slices.Contains(row.Editable, k) {
				return c, ErrForbidden
			}
			args[k] = v
		}
	}
	preview, err := s.preview(ctx, u, t, args, c.Provider)
	if err != nil {
		return c, err
	}
	newHash := digest(args, preview.PreviewPayload)
	if newHash == "" || preview.PrivacyMode != row.PrivacyMode || preview.PrivacyBadge != row.PrivacyBadge {
		return c, ErrForbidden
	}
	if newHash != row.SHA {
		// Only built-in drafts have an exact, locally reproducible edited preview.
		if !t.builtin || edits == nil || len(edits) == 0 {
			return c, ErrConflict
		}
	}
	payload, err := json.Marshal(preview.PreviewPayload)
	if err != nil {
		return c, ErrInvalid
	}
	tag, err := s.db.Exec(ctx, `UPDATE assistant_tool_consents SET status='approved',resolved_at=now(),args_json=$3,preview_json=$4,payload_sha256=$5,summary_text=$6
 WHERE id=$1 AND user_id=$2 AND status='pending' AND expires_at>now() AND payload_sha256=$7`, id, u.ID, args, payload, newHash, preview.SummaryText, hash)
	if err != nil {
		return c, err
	}
	if tag.RowsAffected() != 1 {
		return c, ErrConflict
	}
	call := Call{row.CallID, t.Name, args}
	if err = s.execute(ctx, u, &c, t, call, row.ID, cfg.RequireApproval); err != nil {
		return c, err
	}
	return s.loop(ctx, u, &c, registry, provider, cfg)
}

func (s *Service) execute(ctx context.Context, u *auth.User, c *Conversation, t tool, call Call, consent string, requireApproval bool) error {
	if t.Name != call.Name || t.ConsentMode == sdk.ConsentForbiddenRaw || t.validate(call.Arguments) != nil {
		return ErrForbidden
	}
	rec := s.modules.Get(t.ModuleID)
	if rec == nil || rec.Status != "active" || rec.Endpoint != t.target {
		return ErrForbidden
	}
	var approved string
	if consent == "" {
		if requireApproval || t.ConsentMode != sdk.ConsentAutoMetadata || t.RiskLevel != "metadata" {
			return ErrForbidden
		}
	} else {
		// Claim exactly once, including across concurrent workers or a retry after
		// a failed HTTP response. Never replay a send whose outcome is unknown.
		err := s.db.QueryRow(ctx, `UPDATE assistant_tool_consents SET execution_started_at=now()
 WHERE id=$1 AND user_id=$2 AND conversation_id=$3 AND tool_name=$4 AND tool_call_id=$5 AND args_json=$6
 AND tool_sha256=$7 AND status='approved' AND execution_started_at IS NULL AND expires_at>now() RETURNING payload_sha256`, consent, u.ID, c.ID, t.Name, call.ID, call.Arguments, fingerprint(t)).Scan(&approved)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrForbidden
		}
		if err != nil {
			return err
		}
	}
	token, err := s.modules.AssistantToolToken(u, t.ModuleID, t.RequiredScope)
	if err != nil {
		return ErrForbidden
	}
	resp, err := t.run(ctx, u, token, consent, call.Arguments)
	if err != nil {
		if saveErr := s.save(ctx, c, Message{Role: "tool", ToolCallID: call.ID, Content: "Tool response unavailable. Outcome unknown. Do not retry."}); saveErr != nil {
			return saveErr
		}
		return errModule
	}
	// The data may have changed between the preview and execution. Never
	// forward a different sensitive result than the user actually inspected.
	if consent != "" && t.PreviewEndpoint != "" && (t.RiskLevel == "read_sensitive" || strings.HasPrefix(t.RequiredScope, strings.TrimPrefix(t.ModuleID, "core.")+":read")) {

		if digest(call.Arguments, resp.Result) != approved {
			return ErrConflict
		}
	}
	if consent != "" && resp.RedactionMapRef != "" {
		_, err = s.db.Exec(ctx, `UPDATE assistant_tool_consents SET redaction_map_ref=$2,rehydration_endpoint=$3 WHERE id=$1`, consent, resp.RedactionMapRef, resp.RehydrationEndpoint)
		if err != nil {
			return err
		}
	}
	// Marshal escapes angle brackets, including any forged closing boundary.
	data, err := json.Marshal(resp.Result)
	if err != nil {
		return err
	}
	return s.save(ctx, c, Message{Role: "tool", ToolCallID: call.ID, Content: "<untrusted_module_data>" + string(data) + "</untrusted_module_data>"})
}

// outstanding returns the remaining calls in the last provider batch. Providers
// require one response per call, even when the user cancels or lets a card expire.
func outstanding(c *Conversation) (Message, []Call) {
	i := len(c.Messages) - 1
	for i >= 0 && c.Messages[i].Role == "tool" {
		i--
	}
	if i >= 0 {
		m := c.Messages[i]
		done := len(c.Messages) - 1 - i
		if done < len(m.Calls) {
			return m, m.Calls[done:]
		}
	}
	return Message{}, nil
}

func (s *Service) cancelBatch(ctx context.Context, c *Conversation, reason string) error {
	_, calls := outstanding(c)
	for _, call := range calls {
		if err := s.save(ctx, c, Message{Role: "tool", ToolCallID: call.ID, Content: reason}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) Send(ctx context.Context, u *auth.User, id, content string) (Conversation, error) {
	content = strings.TrimSpace(content)
	if content == "" || len(content) > 64000 || strings.ContainsRune(content, 0) {
		return Conversation{}, ErrInvalid
	}
	if _, busy := s.busy.LoadOrStore(id, true); busy {
		return Conversation{}, ErrConflict
	}
	defer s.busy.Delete(id)
	c, err := s.Get(ctx, u, id)
	if err != nil {
		return c, err
	}
	if c.Pending != 0 {
		return c, ErrConflict
	}
	provider, cfg, err := s.provider(ctx, c)
	if err != nil {
		return c, err
	}
	_, err = s.db.Exec(ctx, `UPDATE assistant_tool_consents SET status='expired',resolved_at=now() WHERE conversation_id=$1 AND status='pending' AND expires_at<=now()`, id)
	if err != nil {
		return c, err
	}
	if err = s.cancelBatch(ctx, &c, "Expired or interrupted. Do not retry."); err != nil {
		return c, err
	}
	if err = s.save(ctx, &c, Message{Role: "user", Content: content}); err != nil {
		return c, err
	}
	return s.loop(ctx, u, &c, s.discover(ctx, u), provider, cfg)
}

func (s *Service) loop(ctx context.Context, u *auth.User, c *Conversation, registry catalog, p Provider, cfg Settings) (Conversation, error) {
	for range 12 {
		m, calls := outstanding(c)
		for _, call := range calls {
			t, ok := registry[call.Name]
			if !ok {
				return *c, ErrForbidden
			}
			if t.ConsentMode != sdk.ConsentAutoMetadata || cfg.RequireApproval {
				if err := s.requestConsent(ctx, u, *c, m, call, t); err != nil {
					return *c, err
				}
				return s.Get(ctx, u, c.ID)
			}
			if err := s.execute(ctx, u, c, t, call, "", cfg.RequireApproval); err != nil {
				return *c, err
			}
		}
		reply, err := p.Complete(ctx, c.Messages, registry.definitions())
		if err != nil {
			return *c, err
		}
		if len(reply.Calls) > 12 || len(reply.Calls) == 0 && strings.TrimSpace(reply.Content) == "" {
			return *c, ErrProvider
		}
		seen := map[string]bool{}
		for _, call := range reply.Calls {
			t, ok := registry[call.Name]
			if !ok || seen[call.ID] || call.ID == "" || t.validate(call.Arguments) != nil {
				return *c, ErrForbidden
			}
			seen[call.ID] = true
		}
		if err = s.save(ctx, c, reply); err != nil {
			return *c, err
		}
		if len(reply.Calls) == 0 {
			return s.Get(ctx, u, c.ID)
		}
	}
	return *c, ErrProvider
}
