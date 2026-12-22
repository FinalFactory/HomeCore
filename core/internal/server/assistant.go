package server

import (
	"errors"
	"net/http"

	"github.com/homecore/homecore/core/internal/assistant"
	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

func (s *Server) assistantRoutes(m *http.ServeMux) {
	a := s.assistant
	route := func(pattern string, handle func(*http.Request, *auth.User) (any, error)) {
		handler := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			result, err := handle(r, auth.UserFromContext(r.Context()))
			switch {
			case err == nil:
				writeJSON(w, 200, result)
			case errors.Is(err, pgx.ErrNoRows):
				writeErr(w, 404, "conversation not found")
			case errors.Is(err, assistant.ErrInvalid):
				writeErr(w, 400, err.Error())
			case errors.Is(err, assistant.ErrForbidden):
				writeErr(w, 403, err.Error())
			case errors.Is(err, assistant.ErrConflict):
				writeErr(w, 409, err.Error())
			case errors.Is(err, assistant.ErrProvider):
				writeErr(w, 502, "Check your assistant provider, model and API key.")
			default:
				writeErr(w, 502, "Assistant request failed. Check the conversation before retrying.")
			}
		}
		if pattern == "PUT /api/assistant/settings" {
			m.HandleFunc(pattern, admin(handler))
		} else {
			m.HandleFunc(pattern, handler)
		}
	}
	route("GET /api/assistant/settings", func(r *http.Request, u *auth.User) (any, error) { return a.Settings(r.Context()) })
	route("PUT /api/assistant/settings", func(r *http.Request, u *auth.User) (any, error) {
		var in assistant.SettingsUpdate
		if sdk.DecodeJSON(nil, r, apiLimit, &in) != nil {
			return nil, assistant.ErrInvalid
		}
		return a.UpdateSettings(r.Context(), in)
	})
	route("GET /api/assistant/tools", func(r *http.Request, u *auth.User) (any, error) { return a.Tools(r.Context(), u), nil })
	route("GET /api/assistant/conversations", func(r *http.Request, u *auth.User) (any, error) {
		list, err := a.List(r.Context(), u)
		return map[string]any{"conversations": list}, err
	})
	route("POST /api/assistant/conversations", func(r *http.Request, u *auth.User) (any, error) {
		var in assistant.CreateRequest
		if r.ContentLength != 0 && sdk.DecodeJSON(nil, r, apiLimit, &in) != nil {
			return nil, assistant.ErrInvalid
		}
		return a.Create(r.Context(), u, in)
	})
	route("GET /api/assistant/conversations/{id}", func(r *http.Request, u *auth.User) (any, error) { return a.Get(r.Context(), u, r.PathValue("id")) })
	route("DELETE /api/assistant/conversations/{id}", func(r *http.Request, u *auth.User) (any, error) {
		return map[string]bool{"deleted": true}, a.Delete(r.Context(), u, r.PathValue("id"))
	})
	route("POST /api/assistant/conversations/{id}/messages", func(r *http.Request, u *auth.User) (any, error) {
		var in struct {
			Content string `json:"content"`
		}
		if sdk.DecodeJSON(nil, r, apiLimit, &in) != nil {
			return nil, assistant.ErrInvalid
		}
		return a.Send(r.Context(), u, r.PathValue("id"), in.Content)
	})
	route("POST /api/assistant/consents/{id}/approve", func(r *http.Request, u *auth.User) (any, error) {
		var in struct {
			Hash  string         `json:"payload_sha256"`
			Edits map[string]any `json:"edited_args"`
		}
		if sdk.DecodeJSON(nil, r, apiLimit, &in) != nil {
			return nil, assistant.ErrInvalid
		}
		return a.ApproveConsent(r.Context(), u, r.PathValue("id"), in.Hash, in.Edits)
	})
	route("POST /api/assistant/consents/{id}/deny", func(r *http.Request, u *auth.User) (any, error) {
		return a.DenyConsent(r.Context(), u, r.PathValue("id"))
	})
}
