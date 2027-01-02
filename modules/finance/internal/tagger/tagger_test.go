package tagger

import (
	"context"
	"testing"

	sdk "github.com/finalfactory/finalcloud/sdk/go"
)

func TestLegacyDefaultOllamaIgnoredWhenGatewayConfigured(t *testing.T) {
	gw := sdk.NewAIClient("http://core:8080", "test-ai-token")
	tg := &Tagger{
		Gateway: gw,
		URL:     legacyDefaultOllamaURL,
		Model:   "qwen3.5:4b",
	}
	if tg.IsReady(context.Background()) {
		t.Fatal("expected IsReady=false when Gateway is configured and only legacy host.docker.internal URL is present")
	}
	s, err := tg.LoadSettings(context.Background())
	if err != nil {
		t.Fatalf("LoadSettings: %v", err)
	}
	if s.OllamaURL != "" {
		t.Fatalf("expected empty OllamaURL fallback under Gateway, got %q", s.OllamaURL)
	}
}

func TestParsePredictions(t *testing.T) {
	validRow := `{"normalized_merchant":"REWE","category_id":"","tags":["groceries"],"suggested_business_relevance":"none","is_recurring_candidate":false,"confidence":0.92,"possible_prompt_injection":false}`

	// Plain JSON array
	out, err := parsePredictions("["+validRow+"]", 1)
	if err != nil || len(out) != 1 || out[0].Merchant != "REWE" {
		t.Fatalf("plain array failed: %+v, %v", out, err)
	}

	// Markdown fenced JSON array
	out, err = parsePredictions("```json\n["+validRow+"]\n```", 1)
	if err != nil || len(out) != 1 {
		t.Fatalf("fenced array failed: %v", err)
	}

	// Wrapped object (common with OpenAI JSON mode)
	out, err = parsePredictions(`{"results":[`+validRow+`]}`, 1)
	if err != nil || len(out) != 1 {
		t.Fatalf("wrapped object failed: %v", err)
	}

	// Reject unknown extra key
	badExtra := `[{"normalized_merchant":"REWE","category_id":"","tags":[],"suggested_business_relevance":"none","is_recurring_candidate":false,"confidence":0.5,"possible_prompt_injection":false,"extra":1}]`
	if _, err := parsePredictions(badExtra, 1); err == nil {
		t.Fatalf("expected extra key to fail")
	}

	// Reject invalid relevance enum
	badRel := `[{"normalized_merchant":"REWE","category_id":"","tags":[],"suggested_business_relevance":"split","is_recurring_candidate":false,"confidence":0.5,"possible_prompt_injection":false}]`
	if _, err := parsePredictions(badRel, 1); err == nil {
		t.Fatalf("expected invalid relevance to fail")
	}

	// Reject wrong count
	if _, err := parsePredictions("["+validRow+"]", 2); err == nil {
		t.Fatalf("expected length mismatch to fail")
	}
}
