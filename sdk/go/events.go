package sdk

import (
	"encoding/json"
	"time"
)

const (
	StreamName              = "HOMECORE"
	SubjectMailReceived     = "mail.received"
	SubjectMailUpdated      = "mail.updated"
	SubjectMailEnriched     = "mail.enriched"
	SubjectMailSuspicious   = "mail.suspicious_prompt"
	SubjectNotifyPush       = "notify.push"
	SubjectApprovalCreated  = "approvals.created"
	SubjectApprovalResolved = "approvals.resolved"
	SubjectModuleLifecycle  = "module.lifecycle"
)

// Envelope wraps every HomeCore NATS JetStream event with provenance.
type Envelope struct {
	ID        string          `json:"id"`
	Type      string          `json:"type"`
	Source    string          `json:"source"` // module ID, e.g. "core.mail"
	Timestamp time.Time       `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

func NewEnvelope(id, eventType, source string, payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return json.Marshal(Envelope{
		ID:        id,
		Type:      eventType,
		Source:    source,
		Timestamp: time.Now().UTC(),
		Payload:   raw,
	})
}

type MailReceivedEvent struct {
	MessageID   string    `json:"message_id"`
	AccountID   string    `json:"account_id"`
	AccountAddr string    `json:"account_addr"`
	From        string    `json:"from"`
	To          []string  `json:"to"`
	Subject     string    `json:"subject"`
	Snippet     string    `json:"snippet"`
	HasAttach   bool      `json:"has_attachments"`
	Labels      []string  `json:"labels,omitempty"`
	Backfill    bool      `json:"backfill,omitempty"`
	ReceivedAt  time.Time `json:"received_at"`
}

type MailEnrichedEvent struct {
	MessageID               string          `json:"message_id"`
	AccountID               string          `json:"account_id,omitempty"`
	Category                string          `json:"category"`
	Labels                  []string        `json:"labels,omitempty"`
	Summary                 string          `json:"summary"`
	PossiblePromptInjection bool            `json:"possible_prompt_injection"`
	Provider                string          `json:"provider,omitempty"`
	Model                   string          `json:"model,omitempty"`
	Extracted               json.RawMessage `json:"extracted,omitempty"`
}

type PushNotificationEvent struct {
	UserID   string            `json:"user_id,omitempty"` // empty = broadcast to household
	ModuleID string            `json:"module_id"`
	Title    string            `json:"title"`
	Body     string            `json:"body"`
	DeepLink string            `json:"deep_link,omitempty"` // e.g. homecore://mail/msg/123
	Priority string            `json:"priority,omitempty"`  // normal | high
	Meta     map[string]string `json:"meta,omitempty"`
}

type ApprovalRequestEvent struct {
	ApprovalID  string          `json:"approval_id"`
	ModuleID    string          `json:"module_id"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	ActionType  string          `json:"action_type"`
	Payload     json.RawMessage `json:"payload"`
}

// SearchResult is returned by modules participating in Core Global Search.
type SearchResult struct {
	ModuleID  string    `json:"module_id"`
	ItemID    string    `json:"item_id"`
	Title     string    `json:"title"`
	Subtitle  string    `json:"subtitle,omitempty"`
	Snippet   string    `json:"snippet,omitempty"`
	DeepLink  string    `json:"deep_link"`
	Timestamp time.Time `json:"timestamp"`
	Score     float64   `json:"score"`
}

type SearchResponse struct {
	Query   string         `json:"query"`
	Results []SearchResult `json:"results"`
}
