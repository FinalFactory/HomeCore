package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/skins"
)

func (s *Server) handleSkins(w http.ResponseWriter, r *http.Request) {
	list, err := s.skinMgr.List(r.Context())
	if err != nil {
		writeErr(w, 500, "cannot list skins")
		return
	}
	s.writeActive(w, r, map[string]any{"skins": list})
}

func (s *Server) writeActive(w http.ResponseWriter, r *http.Request, out map[string]any) {
	skin, scheme, err := s.skinMgr.Active(r.Context(), auth.UserFromContext(r.Context()).ID)
	if err != nil {
		writeErr(w, 500, "cannot load skin")
		return
	}
	out["active_skin"] = skin
	out["active_scheme"] = scheme
	out["skin_id"] = skin.ID
	out["scheme"] = scheme
	writeJSON(w, 200, out)
}

func (s *Server) handleInstallSkin(w http.ResponseWriter, r *http.Request) {
	if auth.UserFromContext(r.Context()).Role != "admin" {
		writeErr(w, 403, "admin required")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 2*skins.MaxSize))
	if err != nil {
		writeErr(w, 413, "invalid or oversized manifest")
		return
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		var req struct {
			SkinYAML     string `json:"skin_yaml"`
			ManifestYAML string `json:"manifest_yaml"`
		}
		if json.Unmarshal(raw, &req) != nil {
			writeErr(w, 400, "invalid JSON")
			return
		}
		if req.SkinYAML != "" {
			raw = []byte(req.SkinYAML)
		} else if req.ManifestYAML != "" {
			raw = []byte(req.ManifestYAML)
		}
	}
	skin, err := s.skinMgr.Install(r.Context(), raw)
	switch {
	case errors.Is(err, skins.ErrInvalid):
		writeErr(w, 400, err.Error())
	case errors.Is(err, skins.ErrInstalled):
		writeErr(w, 409, err.Error())
	case err != nil:
		writeErr(w, 500, "cannot install skin")
	default:
		writeJSON(w, 201, skin)
	}
}

func (s *Server) handleActiveSkin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SkinID string `json:"skin_id"`
		Scheme string `json:"scheme"`
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil || json.Unmarshal(raw, &req) != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	err = s.skinMgr.SetActive(r.Context(), auth.UserFromContext(r.Context()).ID, req.SkinID, req.Scheme)
	if errors.Is(err, skins.ErrUnavailable) {
		writeErr(w, 400, err.Error())
		return
	}
	if err != nil {
		writeErr(w, 500, "cannot save preference")
		return
	}
	s.writeActive(w, r, map[string]any{})
}
