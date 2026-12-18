package rules

import (
	"regexp"
	"slices"
	"strings"
)

type Condition struct {
	Field    string `json:"field"`    // account | from | to | subject | body | has_attachment
	Operator string `json:"operator"` // contains | equals | regex | is_true
	Value    string `json:"value"`
}

type Actions struct {
	AddLabels     []string `json:"add_labels,omitempty"`
	MarkRead      bool     `json:"mark_read,omitempty"`
	Star          bool     `json:"star,omitempty"`
	Archive       bool     `json:"archive,omitempty"`
	NotifyHigh    bool     `json:"notify_high,omitempty"`
	SuppressPush  bool     `json:"suppress_push,omitempty"`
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

type MessageInput struct {
	AccountEmail  string
	From          string
	To            string
	Subject       string
	Body          string
	HasAttachment bool
}

type Outcome struct {
	Labels       []string
	MarkRead     bool
	Star         bool
	Archive      bool
	NotifyHigh   bool
	SuppressPush bool
	MatchedRules []string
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

func matchesCondition(c Condition, msg MessageInput) bool {
	if c.Field == "has_attachment" {
		want := strings.ToLower(c.Value) != "false"
		return msg.HasAttachment == want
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
	default:
		return false
	}
	tLower := strings.ToLower(target)
	vLower := strings.ToLower(c.Value)
	switch c.Operator {
	case "equals":
		return tLower == vLower
	case "regex":
		re, err := regexp.Compile("(?i)" + c.Value)
		if err != nil {
			return false
		}
		return re.MatchString(target)
	default: // "contains"
		return strings.Contains(tLower, vLower)
	}
}
