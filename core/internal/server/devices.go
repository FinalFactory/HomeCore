package server

import (
	"errors"
	"net/http"
	"net/url"
	"runtime"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/modules"
	"github.com/homecore/homecore/core/internal/version"
	sdk "github.com/homecore/homecore/sdk/go"
)

// pairURI is the link a companion app opens or scans to pair with this Core.
func pairURI(host, code string) string {
	return (&url.URL{Scheme: "homecore-pair", Host: host, RawQuery: url.Values{"code": {code}}.Encode()}).String()
}

// buildInfo adds the fields that identify this Core build and how long it has run.
func (s *Server) buildInfo(out map[string]any) map[string]any {
	out["version"] = version.AppVersion
	out["uptime_seconds"] = int64(time.Since(s.started).Seconds())
	out["go_version"] = runtime.Version()
	return out
}

// handlePairCreate issues a short-lived code that signs one new device in as the caller.
func (s *Server) handlePairCreate(w http.ResponseWriter, r *http.Request) {
	code, expiresAt, err := s.authSvc.CreatePairingCode(r.Context(), auth.UserFromContext(r.Context()).ID)
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusCreated, map[string]any{
		"code":       code,
		"expires_at": expiresAt,
		"pair_uri":   pairURI(r.Host, code),
	})
}

// handlePairExchange trades a pairing code for a session. It is public, so
// it shares the login limiter and answers exactly like a password login.
func (s *Server) handlePairExchange(w http.ResponseWriter, r *http.Request) {
	if !s.logins.allowIP(r.RemoteAddr, "pair", 5) {
		w.Header().Set("Retry-After", "60")
		writeErr(w, http.StatusTooManyRequests, "too many pairing attempts")
		return
	}
	var req struct {
		Code       string `json:"code"`
		DeviceName string `json:"device_name"`
	}
	if err := sdk.DecodeJSON(w, r, authLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	tok, u, err := s.authSvc.ExchangePairingCode(r.Context(), req.Code, req.DeviceName)
	if err != nil {
		if errors.Is(err, auth.ErrInvalidPairing) {
			writeErr(w, http.StatusUnauthorized, "invalid or expired pairing code")
		} else {
			internalError(w, err)
		}
		return
	}
	auth.SetSessionCookie(w, s.cfg.IsHTTPS(r), tok)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"user": u, "token": tok})
}

func (s *Server) handleListSessions(w http.ResponseWriter, r *http.Request) {
	list, err := s.authSvc.ListSessions(r.Context(), auth.UserFromContext(r.Context()).ID, auth.ExtractToken(r))
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"sessions": list})
}

// handleRevokeSession signs one of the caller's own devices out. A session of
// another user is reported as missing, so ids cannot be probed.
func (s *Server) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	wasCurrent, err := s.authSvc.RevokeSession(r.Context(), auth.UserFromContext(r.Context()).ID, r.PathValue("id"), auth.ExtractToken(r))
	if err != nil {
		if errors.Is(err, auth.ErrSessionNotFound) {
			writeErr(w, http.StatusNotFound, "session not found")
		} else {
			internalError(w, err)
		}
		return
	}
	if wasCurrent {
		auth.ClearSessionCookie(w)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "current": wasCurrent})
}

func (s *Server) handleGetModuleConfig(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.modMgr.GetModuleConfig(r.Context(), r.PathValue("id"))
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, cfg)
}

// handleUpdateModuleConfig saves env changes and recreates the module container.
// A null value removes a variable; see modules.Manager.UpdateModuleConfig.
func (s *Server) handleUpdateModuleConfig(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Env map[string]*string `json:"env"`
	}
	if err := sdk.DecodeJSON(w, r, apiLimit, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	rec, err := s.modMgr.UpdateModuleConfig(r.Context(), r.PathValue("id"), req.Env)
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, rec)
}

func (s *Server) handleModuleLogs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	logs, err := s.modMgr.ModuleLogs(r.Context(), id, modules.ClampLogTail(r.URL.Query().Get("tail")))
	if err != nil {
		writeModuleLifecycleErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"module_id": id, "logs": logs})
}
