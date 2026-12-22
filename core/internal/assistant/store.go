package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

type Conversation struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Provider    string    `json:"provider"`
	Model       string    `json:"model"`
	ProviderURL string    `json:"-"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	Pending     int       `json:"pending"`
	Messages    []Message `json:"messages,omitempty"`
	Consents    []Consent `json:"consents,omitempty"`
}

type Consent struct {
	ID             string     `json:"id"`
	ConversationID string     `json:"conversation_id"`
	MessageID      string     `json:"message_id"`
	UserID         string     `json:"-"`
	ModuleID       string     `json:"module_id"`
	ToolName       string     `json:"tool_name"`
	CallID         string     `json:"tool_call_id"`
	Risk           string     `json:"risk_level"`
	PrivacyMode    string     `json:"privacy_mode"`
	PrivacyBadge   string     `json:"privacy_badge"`
	Summary        string     `json:"summary_text"`
	Preview        any        `json:"preview_payload"`
	Args           object     `json:"arguments"`
	Editable       []string   `json:"editable_fields"`
	SHA            string     `json:"payload_sha256"`
	ToolSHA        string     `json:"-"`
	Status         string     `json:"status"`
	Ref            string     `json:"redaction_map_ref,omitempty"`
	Endpoint       string     `json:"rehydration_endpoint,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
	ExpiresAt      time.Time  `json:"expires_at"`
}

const conversations = `SELECT id,title,provider,model,provider_url,created_at,updated_at,
 (SELECT count(*) FROM assistant_tool_consents WHERE conversation_id=c.id AND status='pending' AND expires_at>now())
 FROM assistant_conversations c WHERE user_id=$1`

func readConversation(r pgx.Row) (Conversation, error) {
	var c Conversation
	err := r.Scan(&c.ID, &c.Title, &c.Provider, &c.Model, &c.ProviderURL, &c.CreatedAt, &c.UpdatedAt, &c.Pending)
	return c, err
}

func (s *Service) List(ctx context.Context, u *auth.User) ([]Conversation, error) {
	rows, err := s.db.Query(ctx, conversations+" ORDER BY updated_at DESC", u.ID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Conversation, error) { return readConversation(row) })
}

type CreateRequest struct{ Title, Provider, Model string }

func (s *Service) Create(ctx context.Context, u *auth.User, in CreateRequest) (Conversation, error) {
	cfg, err := s.Settings(ctx)
	if err != nil {
		return Conversation{}, err
	}
	if in.Provider == "" {
		in.Provider = cfg.Provider
	}
	if in.Model == "" && in.Provider == cfg.Provider {
		in.Model = cfg.Model
	}
	if !validModel(in.Provider, in.Model) {
		return Conversation{}, ErrInvalid
	}
	var base string
	if in.Provider == "openai_compat" {
		base = cfg.BaseURL
		if !validURL(base) {
			return Conversation{}, ErrInvalid
		}
	}
	title := sdk.TruncateRunes(strings.TrimSpace(in.Title), 100)
	if title == "" {
		title = "Neue Unterhaltung"
	}
	id := uuid.NewString()
	_, err = s.db.Exec(ctx, `INSERT INTO assistant_conversations(id,user_id,title,provider,model,provider_url) VALUES($1,$2,$3,$4,$5,$6)`, id, u.ID, title, in.Provider, in.Model, base)
	if err != nil {
		return Conversation{}, err
	}
	return s.Get(ctx, u, id)
}

func (s *Service) Delete(ctx context.Context, u *auth.User, id string) error {
	if _, busy := s.busy.LoadOrStore(id, true); busy {
		return ErrConflict
	}
	defer s.busy.Delete(id)
	result, err := s.db.Exec(ctx, "DELETE FROM assistant_conversations WHERE user_id=$1 AND id=$2", u.ID, id)
	if err == nil && result.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return err
}

const consents = `SELECT id,conversation_id,message_id,user_id,module_id,tool_name,tool_call_id,risk_level,
 privacy_mode,privacy_badge,summary_text,preview_json,args_json,editable_fields_json,payload_sha256,tool_sha256,
 CASE WHEN status='pending' AND expires_at<=now() THEN 'expired' ELSE status END,
 redaction_map_ref,rehydration_endpoint,created_at,resolved_at,expires_at
 FROM assistant_tool_consents WHERE user_id=$1`

func readConsent(r pgx.Row) (Consent, error) {
	var c Consent
	var a, p []byte
	err := r.Scan(&c.ID, &c.ConversationID, &c.MessageID, &c.UserID, &c.ModuleID, &c.ToolName, &c.CallID, &c.Risk, &c.PrivacyMode, &c.PrivacyBadge, &c.Summary, &p, &a, &c.Editable, &c.SHA, &c.ToolSHA, &c.Status, &c.Ref, &c.Endpoint, &c.CreatedAt, &c.ResolvedAt, &c.ExpiresAt)
	if err == nil {
		err = decode(bytes.NewReader(a), &c.Args)
	}
	if err == nil {
		err = decode(bytes.NewReader(p), &c.Preview)
	}
	return c, err
}

func (s *Service) Get(ctx context.Context, u *auth.User, id string) (Conversation, error) {
	c, err := readConversation(s.db.QueryRow(ctx, conversations+" AND id=$2", u.ID, id))
	if err != nil {
		return c, err
	}
	rows, err := s.db.Query(ctx, `SELECT id,role,content,tool_calls_json,tool_call_id,metadata_json,created_at FROM assistant_messages WHERE conversation_id=$1 ORDER BY seq`, id)
	if err != nil {
		return c, err
	}
	c.Messages, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Message, error) {
		var m Message
		var calls []byte
		err := r.Scan(&m.ID, &m.Role, &m.Content, &calls, &m.ToolCallID, &m.Parts, &m.CreatedAt)
		if err == nil && len(calls) > 0 {
			err = decode(bytes.NewReader(calls), &m.Calls)
		}
		return m, err
	})
	if err != nil {
		return c, err
	}
	rows, err = s.db.Query(ctx, consents+" AND conversation_id=$2 ORDER BY created_at", u.ID, id)
	if err != nil {
		return c, err
	}
	c.Consents, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Consent, error) { return readConsent(r) })
	return c, err
}

func (s *Service) save(ctx context.Context, c *Conversation, m Message) error {
	m.ID = uuid.NewString()
	var title string
	if len(c.Messages) == 0 && c.Title == "Neue Unterhaltung" {
		title = sdk.TruncateRunes(m.Content, 70)
	}
	err := s.db.QueryRow(ctx, `WITH touched AS (
 UPDATE assistant_conversations SET updated_at=clock_timestamp(),title=COALESCE(NULLIF($8,''),title) WHERE id=$1 RETURNING id)
 INSERT INTO assistant_messages(id,conversation_id,role,content,tool_calls_json,tool_call_id,metadata_json)
 SELECT $2,id,$3,$4,$5,$6,$7 FROM touched RETURNING created_at`, c.ID, m.ID, m.Role, m.Content, m.Calls, m.ToolCallID, json.RawMessage(m.Parts), title).Scan(&m.CreatedAt)
	if err == nil {
		c.Messages = append(c.Messages, m)
	}
	return err
}
