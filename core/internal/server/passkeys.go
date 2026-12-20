package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/homecore/homecore/core/internal/auth"
	sdk "github.com/homecore/homecore/sdk/go"
)

func (s *Server) webAuthn(r *http.Request) (*webauthn.WebAuthn, error) {
	return auth.NewWebAuthnForRequest(r, s.cfg.IsHTTPS(r), s.cfg.AllowedOrigins)
}

func (s *Server) handlePasskeySetupBegin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DisplayName string `json:"display_name"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "passkeys require a valid domain or localhost origin")
		return
	}
	cid, options, err := s.authSvc.BeginPasskeySetup(r.Context(), wa, s.challenges, req.DisplayName)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrSetupComplete):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrInvalidDisplayName):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": cid,
		"options":      options,
	})
}

func (s *Server) handlePasskeySetupFinish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChallengeID string          `json:"challenge_id"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, u, err := s.authSvc.FinishPasskeySetup(r.Context(), wa, s.challenges, req.ChallengeID, req.Name, req.Credential)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrSetupComplete):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrInvalidChallenge):
			writeErr(w, http.StatusBadRequest, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	writeJSON(w, http.StatusCreated, map[string]any{"user": u, "token": tok})
}

func (s *Server) handlePasskeyLoginBegin(w http.ResponseWriter, r *http.Request) {
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "passkeys require a valid domain or localhost origin")
		return
	}
	cid, options, err := s.authSvc.BeginPasskeyLogin(wa, s.challenges)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": cid,
		"options":      options,
	})
}

func (s *Server) handlePasskeyLoginFinish(w http.ResponseWriter, r *http.Request) {
	if !s.logins.allow(r.RemoteAddr, "passkey") {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many login attempts")
		return
	}
	var req struct {
		ChallengeID string          `json:"challenge_id"`
		DeviceName  string          `json:"device_name"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, u, err := s.authSvc.FinishPasskeyLogin(r.Context(), wa, s.challenges, req.ChallengeID, req.DeviceName, req.Credential)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidChallenge) {
			writeErr(w, http.StatusBadRequest, err.Error())
		} else {
			writeErr(w, http.StatusUnauthorized, "passkey sign-in failed")
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleRecoveryBegin(w http.ResponseWriter, r *http.Request) {
	if !s.logins.allow(r.RemoteAddr, "recovery") {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many recovery attempts")
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil || strings.TrimSpace(req.Token) == "" {
		writeErr(w, http.StatusBadRequest, "recovery token is required")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "passkeys require a valid domain or localhost origin")
		return
	}
	cid, u, options, err := s.authSvc.BeginPasskeyRecovery(r.Context(), wa, s.challenges, strings.TrimSpace(req.Token))
	if err != nil {
		if errors.Is(err, auth.ErrInvalidRecovery) {
			writeErr(w, http.StatusUnauthorized, err.Error())
		} else {
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": cid,
		"user":         u,
		"options":      options,
	})
}

func (s *Server) handleRecoveryFinish(w http.ResponseWriter, r *http.Request) {
	if !s.logins.allow(r.RemoteAddr, "recovery") {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many recovery attempts")
		return
	}
	var req struct {
		Token         string          `json:"token"`
		ChallengeID   string          `json:"challenge_id"`
		Name          string          `json:"name"`
		ClearExisting bool            `json:"clear_existing"`
		Credential    json.RawMessage `json:"credential"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	tok, u, err := s.authSvc.FinishPasskeyRecovery(
		r.Context(), wa, s.challenges,
		strings.TrimSpace(req.Token), req.ChallengeID, req.Name, req.ClearExisting, req.Credential,
	)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidRecovery):
			writeErr(w, http.StatusUnauthorized, err.Error())
		default:
			writeErr(w, http.StatusBadRequest, err.Error())
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleListPasskeys(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	list, hasPassword, err := s.authSvc.ListPasskeys(r.Context(), u.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"passkeys":     list,
		"has_password": hasPassword,
	})
}

func (s *Server) handleAddPasskeyBegin(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "passkeys require a valid domain or localhost origin")
		return
	}
	cid, options, err := s.authSvc.BeginAddPasskey(r.Context(), wa, s.challenges, u)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challenge_id": cid,
		"options":      options,
	})
}

func (s *Server) handleAddPasskeyFinish(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		ChallengeID string          `json:"challenge_id"`
		Name        string          `json:"name"`
		Credential  json.RawMessage `json:"credential"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	wa, err := s.webAuthn(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	info, err := s.authSvc.FinishAddPasskey(r.Context(), wa, s.challenges, u, req.ChallengeID, req.Name, req.Credential)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, info)
}

func (s *Server) handleDeletePasskey(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	err := s.authSvc.DeletePasskey(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrLockoutPrevented):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrPasskeyNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var req struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	err := s.authSvc.SetPassword(r.Context(), u.ID, req.CurrentPassword, req.NewPassword)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrCredentials):
			writeErr(w, http.StatusUnauthorized, "current password is incorrect")
		case errors.Is(err, auth.ErrLockoutPrevented):
			writeErr(w, http.StatusConflict, err.Error())
		case errors.Is(err, auth.ErrInvalidUser):
			writeErr(w, http.StatusBadRequest, "password must be at least 8 characters")
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// --- Household user management (admin-only) ---

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.authSvc.ListUsers(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Role        string `json:"role"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	role := strings.TrimSpace(strings.ToLower(req.Role))
	if role == "" {
		role = "member"
	}
	if role != "admin" && role != "member" {
		writeErr(w, http.StatusBadRequest, "role must be 'admin' or 'member'")
		return
	}
	u, err := s.authSvc.CreateUser(r.Context(), req.Username, req.DisplayName, req.Password, role)
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrInvalidUser):
			writeErr(w, http.StatusBadRequest, err.Error())
		case auth.IsUniqueViolation(err):
			writeErr(w, http.StatusConflict, auth.ErrUserExists.Error())
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"user": u})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	actor := auth.UserFromContext(r.Context())
	err := s.authSvc.DeleteUser(r.Context(), actor.ID, r.PathValue("id"))
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrLockoutPrevented):
			writeErr(w, http.StatusConflict, "cannot delete your own account")
		case errors.Is(err, auth.ErrUserNotFound):
			writeErr(w, http.StatusNotFound, err.Error())
		default:
			internalError(w, err)
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
