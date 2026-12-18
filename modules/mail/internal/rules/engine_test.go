package rules

import "testing"

func TestRuleEngineCompoundMatchAndPriority(t *testing.T) {
	ruleSet := []Rule{
		{
			ID:        "r-2fa",
			Name:      "Instant 2FA highlight",
			Enabled:   true,
			MatchMode: "any",
			Conditions: []Condition{
				{Field: "subject", Operator: "contains", Value: "verification code"},
				{Field: "subject", Operator: "contains", Value: "login code"},
			},
			Actions: Actions{
				AddLabels:  []string{"2fa"},
				NotifyHigh: true,
			},
		},
		{
			ID:        "r-holz",
			Name:      "Holz orders",
			Enabled:   true,
			MatchMode: "all",
			Conditions: []Condition{
				{Field: "account", Operator: "equals", Value: "shop@mydomain.de"},
				{Field: "subject", Operator: "contains", Value: "holz"},
			},
			Actions: Actions{
				AddLabels: []string{"baumarkt", "haus"},
				Star:      true,
			},
		},
	}

	out := Evaluate(ruleSet, MessageInput{
		AccountEmail: "shop@mydomain.de",
		Subject:      "Versandbestätigung: Eiche Holzleiste 240cm",
		Body:         "Ihre Bestellung ist unterwegs.",
	})
	if !out.Star || len(out.Labels) != 2 {
		t.Fatalf("expected holz rule to match and star, got %+v", out)
	}
	if out.NotifyHigh {
		t.Fatalf("did not expect 2fa rule to match")
	}
}
