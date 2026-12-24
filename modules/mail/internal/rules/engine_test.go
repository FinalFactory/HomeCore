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

func TestAICategoryAndLabelRules(t *testing.T) {
	ruleSet := []Rule{
		{
			ID:        "r-spam",
			Name:      "Auto-Spam",
			Enabled:   true,
			MatchMode: "any",
			Conditions: []Condition{
				{Field: "ai_category", Operator: "equals", Value: "spam"},
				{Field: "ai_label", Operator: "equals", Value: "phishing"},
			},
			Actions: Actions{MarkSpam: true, MarkRead: true},
			SafetyMode: "auto",
		},
		{
			ID:        "r-pkg",
			Name:      "Archive packages",
			Enabled:   true,
			MatchMode: "all",
			Conditions: []Condition{
				{Field: "label", Operator: "equals", Value: "package"},
			},
			Actions: Actions{Archive: true, AddLabels: []string{"deliveries"}},
			SafetyMode: "auto",
		},
	}
	for _, r := range ruleSet {
		if err := r.Validate(); err != nil {
			t.Fatalf("rule %s failed validation: %v", r.ID, err)
		}
		if !r.UsesAI() {
			t.Fatalf("expected rule %s UsesAI=true", r.ID)
		}
	}

	spamOut := Evaluate(ruleSet, MessageInput{AICategory: "spam", AILabels: []string{"scam"}, Labels: []string{"spam"}})
	if !spamOut.MarkSpam || !spamOut.MarkRead || spamOut.Archive {
		t.Fatalf("expected spam rule to mark spam+read, got %+v", spamOut)
	}

	pkgOut := Evaluate(ruleSet, MessageInput{AICategory: "package", Labels: []string{"package"}})
	if !pkgOut.Archive || pkgOut.MarkSpam || len(pkgOut.Labels) != 1 || pkgOut.Labels[0] != "deliveries" {
		t.Fatalf("expected package rule to archive+label, got %+v", pkgOut)
	}
}
