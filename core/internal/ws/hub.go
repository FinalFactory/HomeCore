package ws

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/nats-io/nats.go"
)

type client struct {
	userID string
	token  string
	conn   *websocket.Conn
	send   chan []byte
}

// Hub maintains active WebSocket connections for Web UI and Android Companion push.
type Hub struct {
	mu       sync.RWMutex
	clients  map[*client]struct{}
	authSvc  *auth.Service
	upgrader websocket.Upgrader
}

func NewHub(authSvc *auth.Service, nc *nats.Conn, allowOrigin func(*http.Request) bool) *Hub {
	h := &Hub{
		clients:  make(map[*client]struct{}),
		authSvc:  authSvc,
		upgrader: websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 4096, CheckOrigin: allowOrigin},
	}
	if nc != nil {
		for _, subj := range []string{
			sdk.SubjectNotifyPush,
			sdk.SubjectAssistantConsentRequired,
			sdk.SubjectMailReceived,
			sdk.SubjectMailUpdated,
			sdk.SubjectApprovalResolved,
			sdk.SubjectMailEnriched,
			sdk.SubjectMailSuspicious,
			sdk.SubjectModuleLifecycle,
		} {
			s := subj
			_, err := nc.Subscribe(s, func(msg *nats.Msg) {
				h.Broadcast(s, msg.Data)
			})
			if err != nil {
				log.Printf("ws hub subscribe %s failed: %v", s, err)
			}
		}
	}
	return h
}

func (h *Hub) Broadcast(eventType string, rawPayload []byte) {
	var userID string
	if eventType == sdk.SubjectNotifyPush || eventType == sdk.SubjectAssistantConsentRequired {
		var env sdk.Envelope
		var push sdk.PushNotificationEvent
		if json.Unmarshal(rawPayload, &env) != nil || env.Type != eventType || json.Unmarshal(env.Payload, &push) != nil {
			return
		}
		userID = push.UserID
		if eventType == sdk.SubjectAssistantConsentRequired && userID == "" {
			return
		}
	}
	frame, err := json.Marshal(map[string]any{
		"event":     eventType,
		"timestamp": time.Now().UTC(),
		"data":      json.RawMessage(rawPayload),
	})
	if err != nil {
		return
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		if userID != "" && c.userID != userID {
			continue
		}
		select {
		case c.send <- frame:
		default:
			// Drop frame if client is stalled; readPump will clean up dead sockets.
		}
	}
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	token := auth.ExtractToken(r)
	u, err := h.authSvc.ResolveToken(r.Context(), token)
	if err != nil {
		http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
		return
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	c := &client{
		userID: u.ID,
		token:  token,
		conn:   conn,
		send:   make(chan []byte, 64),
	}
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()

	go h.writePump(r.Context(), c)
	h.readPump(c)
}

func (h *Hub) readPump(c *client) {
	defer func() {
		h.mu.Lock()
		delete(h.clients, c)
		h.mu.Unlock()
		close(c.send)
		_ = c.conn.Close()
	}()
	c.conn.SetReadLimit(4096)
	_ = c.conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(90 * time.Second))
	})
	for {
		if _, _, err := c.conn.ReadMessage(); err != nil {
			return
		}
	}
}

func (h *Hub) writePump(ctx context.Context, c *client) {
	defer c.conn.Close()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case msg, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ctx.Done():
			return
		case <-ticker.C:
			work, cancel := context.WithTimeout(ctx, 5*time.Second)
			u, err := h.authSvc.ResolveToken(work, c.token)
			cancel()
			if err != nil || u.ID != c.userID {
				return
			}
			_ = c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}
