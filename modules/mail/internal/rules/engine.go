package rules

import (
	"errors"
	"regexp"
	"slices"
	"strings"
)

type Condition struct {
	Field    string `json:"field"`    // account | from | to | subject | body | has_attachment | ai_category | ai_label | label
	Operator string `json:"operator"` // contains | equals | regex | is_true
	Value    string `json:"value"`
}

type Actions struct {
	AddLabels    []string `json:"add_labels,omitempty"`
	MarkRead     bool     `json:"mark_read,omitempty"`
	Star         bool     `json:"star,omitempty"`
	Archive      bool     `json:"archive,omitempty"`
	MarkSpam     bool     `json:"mark_spam,omitempty"`
	NotifyHigh   bool     `json:"notify_high,omitempty"`
	SuppressPush bool     `json:"suppress_push,omitempty"`
}

type Rule struct {
	ID         string      `json:"id"`
	Name       string      `json:"name"`
	Enabled    bool        `json:"enabled"`
	Priority   int         `json:"priority"`
	MatchMode  string      `json:"match_mode"` // all | any | none
	Conditions []Condition `json:"conditions"`
	Actions    Actions     `json:"actions"`
	SafetyMode string      `json:"safety_mode"` // auto | approve
}

// UsesAI reports whether this rule depends on AI enrichment or message labels,
// meaning it should be evaluated after Mail Sorter enriches the message.
func (r Rule) UsesAI() bool {
	for _, c := range r.Conditions {
		if c.Field == "ai_category" || c.Field == "ai_label" || c.Field == "label" {
			return true
		}
	}
	return false
}

type MessageInput struct {
	AccountEmail  string
	From          string
	To            string
	Subject       string
	Body          string
	HasAttachment bool
	AICategory    string
	AILabels      []string
	Labels        []string
}

type Outcome struct {
	Labels       []string
	MarkRead     bool
	Star         bool
	Archive      bool
	MarkSpam     bool
	NotifyHigh   bool
	SuppressPush bool
	MatchedRules []string
}

func (r Rule) Validate() error {
	if strings.TrimSpace(r.Name) == "" || len(r.Conditions) == 0 {
		return errors.New("name and at least one condition are required")
	}
	if r.Priority < 0 || r.Priority > 2147483647 {
		return errors.New("invalid priority")
	}
	if r.MatchMode != "any" && r.MatchMode != "all" && r.MatchMode != "none" {
		return errors.New("invalid match mode")
	}
	if r.SafetyMode != "auto" && r.SafetyMode != "approve" {
		return errors.New("invalid safety mode")
	}
	for _, c := range r.Conditions {
		switch c.Field {
		case "has_attachment":
			if c.Operator != "is_true" || (c.Value != "" && c.Value != "true" && c.Value != "false") {
				return errors.New("attachment conditions require a boolean")
			}
			continue
		case "account", "from", "to", "subject", "body", "ai_category", "ai_label", "label":
		default:
			return errors.New("invalid condition field")
		}
		if c.Value == "" {
			return errors.New("condition value is required")
		}
		switch c.Operator {
		case "equals", "contains":
		case "regex":
			if _, err := regexp.Compile("(?i)" + c.Value); err != nil {
				return errors.New("invalid regular expression")
			}
		default:
			return errors.New("invalid condition operator")
		}
	}
	return nil
}

func Evaluate(rules []Rule, msg MessageInput) Outcome {
	var out Outcome
	for _, r := range rules {
		if !r.Enabled || len(r.Conditions) == 0 {
			continue
		}
		if !matchesRule(r, msg) {
			continue
		}
		out.MatchedRules = append(out.MatchedRules, r.ID)
		for _, lbl := range r.Actions.AddLabels {
			if lbl != "" && !slices.Contains(out.Labels, lbl) {
				out.Labels = append(out.Labels, lbl)
			}
		}
		if r.Actions.MarkRead {
			out.MarkRead = true
		}
		if r.Actions.Star {
			out.Star = true
		}
		if r.Actions.Archive {
			out.Archive = true
		}
		if r.Actions.MarkSpam {
			out.MarkSpam = true
		}
		if r.Actions.NotifyHigh {
			out.NotifyHigh = true
		}
		if r.Actions.SuppressPush {
			out.SuppressPush = true
		}
	}
	return out
}

func matchesRule(r Rule, msg MessageInput) bool {
	matched := 0
	for _, c := range r.Conditions {
		if matchesCondition(c, msg) {
			matched++
		}
	}
	switch r.MatchMode {
	case "any":
		return matched > 0
	case "none":
		return matched == 0
	default: // "all"
		return matched == len(r.Conditions)
	}
}

func matchText(op, target, value string) bool {
	tLower := strings.ToLower(target)
	vLower := strings.ToLower(value)
	switch op {
	case "equals":
		return tLower == vLower
	case "regex":
		re, err := regexp.Compile("(?i)" + value)
		if err != nil {
			return false
		}
		return re.MatchString(target)
	default: // "contains"
		return strings.Contains(tLower, vLower)
	}
}

func matchesCondition(c Condition, msg MessageInput) bool {
	if c.Field == "has_attachment" {
		want := strings.ToLower(c.Value) != "false"
		return msg.HasAttachment == want
	}
	if c.Field == "ai_label" {
		for _, lbl := range msg.AILabels {
			if matchText(c.Operator, lbl, c.Value) {
				return true
			}
		}
		return false
	}
	if c.Field == "label" {
		for _, lbl := range msg.Labels {
			if matchText(c.Operator, lbl, c.Value) {
				return true
			}
		}
		return false
	}
	var target string
	switch c.Field {
	case "account":
		target = msg.AccountEmail
	case "from":
		target = msg.From
	case "to":
		target = msg.To
	case "subject":
		target = msg.Subject
	case "body":
		target = msg.Body
	case "ai_category":
		target = msg.AICategory
	default:
		return false
	}
	return matchText(c.Operator, target, c.Value)
}
