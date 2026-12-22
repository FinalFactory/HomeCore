package ws

import (
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func TestPushAudience(t *testing.T) {
	h := NewHub(nil, nil, nil)
	a, b := &client{userID: "a", send: make(chan []byte, 4)}, &client{userID: "b", send: make(chan []byte, 4)}
	h.clients[a] = struct{}{}
	h.clients[b] = struct{}{}
	for _, id := range []string{"a", ""} {
		raw, _ := sdk.NewEnvelope("event", sdk.SubjectNotifyPush, "core.mail", sdk.PushNotificationEvent{UserID: id})
		h.Broadcast(sdk.SubjectNotifyPush, raw)
	}
	if len(a.send) != 2 || len(b.send) != 1 {
		t.Errorf("push counts %d %d", len(a.send), len(b.send))
	}
}

func TestConsentAudience(t *testing.T) {
	h := NewHub(nil, nil, nil)
	a, b := &client{userID: "a", send: make(chan []byte, 4)}, &client{userID: "b", send: make(chan []byte, 4)}
	h.clients[a] = struct{}{}
	h.clients[b] = struct{}{}
	for _, id := range []string{"a", ""} {
		raw, _ := sdk.NewEnvelope("event", sdk.SubjectAssistantConsentRequired, "core", map[string]string{"user_id": id})
		h.Broadcast(sdk.SubjectAssistantConsentRequired, raw)
	}
	if len(a.send) != 1 || len(b.send) != 0 {
		t.Fatal("consent broadcast to wrong audience")
	}
}
