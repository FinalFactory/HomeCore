package assistant

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func TestNativeToolRoundTrips(t *testing.T) {
	for _, test := range []struct {
		provider, header, tool, result, reply, done string
	}{
		{"gemini", "x-goog-api-key", "functionDeclarations", "functionResponse",
			`{"candidates":[{"content":{"parts":[{"thoughtSignature":"preserved","functionCall":{"id":"call-1","name":"calendar__list_events","args":{}}}]}}]}`,
			`{"candidates":[{"content":{"parts":[{"text":"Done"}]}}]}`},
		{"claude", "x-api-key", "input_schema", "tool_result",
			`{"content":[{"type":"tool_use","id":"call-1","name":"calendar__list_events","input":{}}]}`,
			`{"content":[{"type":"text","text":"Done"}]}`},
		{"openai", "Authorization", "parameters", "tool_call_id",
			`{"choices":[{"message":{"tool_calls":[{"id":"call-1","function":{"name":"calendar__list_events","arguments":"{}"}}]}}]}`,
			`{"choices":[{"message":{"content":"Done"}}]}`},
	} {
		t.Run(test.provider, func(t *testing.T) {
			mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, _ := io.ReadAll(r.Body)
				data := string(raw)
				if !strings.HasSuffix(r.Header.Get(test.header), "secret") || !strings.Contains(data, test.tool) || !strings.Contains(data, "untrusted_module_data") || strings.Contains(data, "secret") {
					t.Error("wrong wire format", data)
				}
				if strings.Contains(data, "test result") {
					if !strings.Contains(data, test.result) || !strings.Contains(data, "call-1") {
						t.Error("wrong result", data)
					}
					if test.provider == "gemini" && !strings.Contains(data, "preserved") {
						t.Error("lost signature")
					}
					io.WriteString(w, test.done)
				} else {
					io.WriteString(w, test.reply)
				}
			}))
			defer mock.Close()
			r := remote{mock.URL, "secret", mock.Client()}
			var p Provider
			switch test.provider {
			case "gemini":
				p = gemini{r}
			case "claude":
				p = claude{r, "model"}
			default:
				p = openAI{r, "model"}
			}
			history := []Message{{Role: "user", Content: "Events?"}}
			tools := []sdk.AssistantTool{{Name: "calendar.list_events", Description: "List events", ParametersSchema: schema("", "from")}}
			msg, err := p.Complete(t.Context(), history, tools)
			if err != nil || len(msg.Calls) != 1 || msg.Calls[0].Name != tools[0].Name || msg.Calls[0].ID != "call-1" {
				t.Fatal("call", msg, err)
			}
			history = append(history, msg, Message{Role: "tool", ToolCallID: msg.Calls[0].ID, Content: "test result"})
			reply, err := p.Complete(t.Context(), history, tools)
			if err != nil || reply.Content != "Done" {
				t.Fatal("resume", reply, err)
			}
		})
	}
}
