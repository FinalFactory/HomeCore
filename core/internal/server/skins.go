package server

import (
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/skins"
	sdk "github.com/homecore/homecore/sdk/go"
)

func (s *Server) handleSkins(w http.ResponseWriter, r *http.Request) {
	list, err := s.skinMgr.List(r.Context())
	if err != nil {
		internalError(w, err)
		return
	}
	s.writeActive(w, r, map[string]any{"skins": list})
}

// writeActive answers with out plus the caller's active skin. The skin list and
// the UI manifest both go through it, and neither may be cached: a stale copy
// would keep showing a skin or module set that has since changed.
func (s *Server) writeActive(w http.ResponseWriter, r *http.Request, out map[string]any) {
	skin, scheme, err := s.skinMgr.Active(r.Context(), auth.UserFromContext(r.Context()).ID)
	if err != nil {
		internalError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	out["active_skin"] = skin
	out["active_scheme"] = scheme
	out["skin_id"] = skin.ID
	out["scheme"] = scheme
	writeJSON(w, 200, out)
}

func (s *Server) handleInstallSkin(w http.ResponseWriter, r *http.Request) {
	var raw []byte
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			SkinYAML     string `json:"skin_yaml"`
			ManifestYAML string `json:"manifest_yaml"`
		}
		if sdk.DecodeJSON(w, r, apiLimit, &req) != nil {
			writeErr(w, 400, "invalid JSON")
			return
		}
		if req.SkinYAML != "" {
			raw = []byte(req.SkinYAML)
		} else if req.ManifestYAML != "" {
			raw = []byte(req.ManifestYAML)
		}
	} else {
		var err error
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, skins.MaxSize))
		if err != nil {
			writeErr(w, 413, "invalid or oversized manifest")
			return
		}
	}
	skin, err := s.skinMgr.Install(r.Context(), raw)
	switch {
	case errors.Is(err, skins.ErrInvalid):
		writeErr(w, 400, err.Error())
	case errors.Is(err, skins.ErrInstalled):
		writeErr(w, 409, err.Error())
	case err != nil:
		internalError(w, err)
	default:
		writeJSON(w, 201, skin)
	}
}

func (s *Server) handleActiveSkin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SkinID string `json:"skin_id"`
		Scheme string `json:"scheme"`
	}
	if sdk.DecodeJSON(w, r, apiLimit, &req) != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	err := s.skinMgr.SetActive(r.Context(), auth.UserFromContext(r.Context()).ID, req.SkinID, req.Scheme)
	if errors.Is(err, skins.ErrUnavailable) {
		writeErr(w, 400, err.Error())
		return
	}
	if err != nil {
		internalError(w, err)
		return
	}
	s.writeActive(w, r, map[string]any{})
}
