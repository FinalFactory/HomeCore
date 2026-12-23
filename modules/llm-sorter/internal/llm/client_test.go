package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

const appointment = `{"category":"appointment","labels":["meeting"],"summary":"Dentist","possible_prompt_injection":false,"extracted":{"carrier":null,"tracking_number":null,"invoice_amount":null,"appointment":{"title":"Dentist","start_iso":"2027-01-05T13:00:00+01:00","end_iso":"2027-01-05T14:00:00+01:00","location":"Bonn"}}}`

func mock(t *testing.T, provider, output string) Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Stream   bool
			Messages []struct{ Role, Content string }
			Format   json.RawMessage
			Response struct {
				Type       string
				Definition struct {
					Strict bool
					Schema json.RawMessage
				} `json:"json_schema"`
			} `json:"response_format"`
		}
		if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "test" || body.Stream || len(body.Messages) != 2 || body.Messages[1].Role != "user" {
			t.Error("wrong request")
			w.WriteHeader(400)
			return
		}
		var input Mail
		if json.Unmarshal([]byte(body.Messages[1].Content), &input) != nil || strings.Contains(input.Body, "<") || strings.Contains(input.Body, "hidden") || len(strings.Fields(input.Body)) != 1200 || !strings.HasPrefix(input.Body, "Grüße &") {
			t.Error("unexpected mail preprocessing")
		}
		message := map[string]any{"content": output}
		if provider == "ollama" {
			if r.URL.Path != "/api/chat" || r.Header.Get("Authorization") != "" || !strings.Contains(string(body.Format), "possible_prompt_injection") {
				t.Error("invalid Ollama request")
			}
			json.NewEncoder(w).Encode(map[string]any{"message": message})
		} else {
			if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" || body.Response.Type != "json_schema" || !body.Response.Definition.Strict || !strings.Contains(string(body.Response.Definition.Schema), "appointment") {
				t.Error("invalid OpenAI request")
			}
			json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": message}}})
		}
	}))
	t.Cleanup(server.Close)
	return Client{Config: Config{Provider: provider, Endpoint: server.URL, Model: "test", Acknowledged: true}, APIKey: "test-key"}
}

var mail = Mail{Subject: "Hello", HTML: "<script>hidden</script><style>hidden</style><p>Grüße &amp;</p>" + strings.Repeat("Welt ", 1300)}

func TestAppointment(t *testing.T) {
	for _, provider := range []string{"ollama", "openai"} {
		t.Run(provider, func(t *testing.T) {
			result, err := mock(t, provider, appointment).Classify(context.Background(), mail)
			if err != nil {
				t.Fatal(err)
			}
			events := result.Events("msg")
			if len(events) != 2 || events[0].Subject != sdk.SubjectMailEnriched || events[1].Subject != sdk.SubjectApprovalCreated {
				t.Fatal(events)
			}
			proposal := events[1].Payload.(sdk.ApprovalRequestEvent)
			var a Appointment
			if proposal.ActionType != "calendar.create_event" || proposal.ApprovalID == "" || proposal.ApprovalID != result.Events("msg")[1].Payload.(sdk.ApprovalRequestEvent).ApprovalID || json.Unmarshal(proposal.Payload, &a) != nil || a.Title != "Dentist" || a.Start.UTC().Hour() != 12 {
				t.Fatal(proposal)
			}
		})
	}
}

func TestSuppressInjection(t *testing.T) {
	output := strings.Replace(appointment, "false", "true", 1)
	result, err := mock(t, "openai", output).Classify(context.Background(), mail)
	if err != nil {
		t.Fatal(err)
	}
	events := result.Events("msg")
	if len(events) != 1 || events[0].Subject != sdk.SubjectMailSuspicious || !events[0].Payload.(sdk.MailEnrichedEvent).PossiblePromptInjection || result.Extracted.Appointment != nil {
		t.Fatal(events)
	}
}

func TestStrictOutput(t *testing.T) {
	for _, bad := range []string{"", appointment + "{}",
		strings.Replace(appointment, `"possible_prompt_injection":false,`, "", 1),
		strings.Replace(appointment, "false", "null", 1),
		strings.Replace(appointment, "false", `false,"tool":"send"`, 1),
		strings.Replace(appointment, "14:00", "12:00", 1),
		strings.Replace(appointment, "appointment", "unknown", 1)} {
		if _, err := mock(t, "ollama", bad).Classify(context.Background(), mail); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestCloudConsent(t *testing.T) {
	c := mock(t, "openai", appointment)
	c.Config.Acknowledged = false
	if _, err := c.Classify(context.Background(), mail); err == nil {
		t.Error("accepted missing consent")
	}
	c.Config.Acknowledged = true
	c.Config.Endpoint = "http://example.org"
	if c.Config.Validate() == nil {
		t.Error("accepted non-TLS cloud")
	}
}

func TestProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "private data", 503) }))
	defer server.Close()
	c := Client{Config: Config{Provider: "ollama", Endpoint: server.URL, Model: "test"}}
	if _, err := c.Classify(context.Background(), mail); err == nil || strings.Contains(err.Error(), "private") {
		t.Fatal(err)
	}
}

func TestOllamaModelNotFoundError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, `{"error":"secret internal"}`, 404) }))
	defer server.Close()
	c := Client{Config: Config{Provider: "ollama", Endpoint: server.URL, Model: "qwen3.5:4b"}}
	_, err := c.Classify(context.Background(), mail)
	if err == nil || !strings.Contains(err.Error(), "not found in Ollama") || !strings.Contains(err.Error(), "ollama pull qwen3.5:4b") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected 404 error: %v", err)
	}
}

func TestSpamDefaultAndCustomCategories(t *testing.T) {
	// Default categories must include spam and clarify prompt injection vs scams.
	spamOut := `{"category":"spam","labels":["scam","phishing"],"summary":"Lottery prize scam","possible_prompt_injection":false,"extracted":{"carrier":null,"tracking_number":null,"invoice_amount":null,"appointment":{"title":"","start_iso":"","end_iso":"","location":""}}}`
	res, err := mock(t, "ollama", "```json\n"+spamOut+"\n```").Classify(context.Background(), mail)
	if err != nil {
		t.Fatalf("expected default spam category and empty appointment normalization to pass, got: %v", err)
	}
	if res.Category != "spam" || res.Suspicious || res.Extracted.Appointment != nil {
		t.Fatalf("unexpected spam result: %+v", res)
	}

	// Custom categories must flow into schema and validator.
	var sawGaming bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
			Format   json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if strings.Contains(string(body.Format), `"gaming"`) && strings.Contains(body.Messages[0].Content, "gaming: Steam and game store receipts") {
			sawGaming = true
		}
		json.NewEncoder(w).Encode(map[string]any{
			"message": map[string]any{
				"content": `{"category":"gaming","labels":["steam"],"summary":"Steam receipt","possible_prompt_injection":false,"extracted":{"carrier":null,"tracking_number":null,"invoice_amount":19.99,"appointment":null}}`,
			},
		})
	}))
	defer srv.Close()

	c := Client{Config: Config{
		Provider: "ollama",
		Endpoint: srv.URL,
		Model:    "qwen2.5:7b",
		Categories: []Category{
			{Name: "gaming", Description: "Steam and game store receipts"},
			{Name: "spam", Description: "Scams and junk"},
			{Name: "other", Description: "Everything else"},
		},
	}}
	customRes, err := c.Classify(context.Background(), mail)
	if err != nil || !sawGaming || customRes.Category != "gaming" {
		t.Fatalf("custom category failed: res=%+v err=%v sawGaming=%v", customRes, err, sawGaming)
	}
	if _, err := NormalizeCategories([]Category{{Name: "bad name!"}}); err == nil {
		t.Fatal("expected invalid category name to fail validation")
	}
}

func TestThinkingMode(t *testing.T) {
	for _, provider := range []string{"ollama", "openai"} {
		for _, disable := range []bool{false, true} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				think, present := body["think"]
				if present != (provider == "ollama" && disable) || (present && think != false) {
					t.Error(provider, disable, think)
				}
				w.WriteHeader(503)
			}))
			c := Client{Config: Config{Provider: provider, Model: "test", Acknowledged: true, Endpoint: srv.URL, DisableThinking: disable}}
			if _, err := c.Classify(t.Context(), mail); err == nil || err.Error() != "provider HTTP 503" {
				t.Error(err)
			}
			srv.Close()
		}
	}
}
