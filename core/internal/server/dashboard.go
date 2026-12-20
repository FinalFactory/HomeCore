package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/homecore/homecore/core/internal/auth"
	"github.com/homecore/homecore/core/internal/modules"
	sdk "github.com/homecore/homecore/sdk/go"
)

// A stopped managed container can still report a dashboard warning. A legacy
// active row without an installation should contribute neither widgets nor UI.
func (s *Server) showModule(m *modules.ModuleRecord, includeStopped bool) bool {
	return m.Status == "active" && (!s.modMgr.DockerAvailable() || m.Manifest.Runtime.Type != "container" ||
		m.Healthy || m.Container != nil && (includeStopped || m.Container.State == "running"))
}

func (s *Server) handleDashboardWidgets(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	// List is sorted by ID. Assign one slot per request to preserve this order.
	selected := make([]*modules.ModuleRecord, 0)
	for _, m := range s.modMgr.List(ctx) {
		if cfg := m.Manifest.UI.Widget; cfg != nil && cfg.Enabled && s.showModule(m, true) {
			selected = append(selected, m)
		}
	}
	widgets := make([]sdk.ModuleWidget, len(selected))
	var wg sync.WaitGroup
	for i, m := range selected {
		wg.Go(func() { widgets[i] = s.fetchWidget(ctx, m) })
	}
	wg.Wait()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"widgets": widgets})
}

func (s *Server) fetchWidget(ctx context.Context, m *modules.ModuleRecord) sdk.ModuleWidget {
	cfg := m.Manifest.UI.Widget
	title := cfg.Title
	if title == "" {
		title = m.Name
	}
	failure := sdk.ModuleWidget{ModuleID: m.ID, Title: title, Status: "error", StatusText: "Unreachable", UpdatedAt: time.Now().UTC(),
		Alerts: []sdk.WidgetAlert{{Level: "error", Message: "Module is unreachable or starting up"}}}
	if !m.Healthy {
		return failure
	}
	target := strings.TrimRight(m.Endpoint, "/") + "/" + strings.TrimLeft(cfg.Endpoint, "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return failure
	}
	token, err := s.modMgr.IssueTokenFor(m, auth.UserFromContext(ctx))
	if err != nil {
		return failure
	}
	req.Header.Set(sdk.HeaderModuleToken, token)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return failure
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return failure
	}
	const limit = 256 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var widget sdk.ModuleWidget
	if err != nil || len(data) > limit || json.Unmarshal(data, &widget) != nil || widget.Status == "" {
		return failure
	}
	widget.ModuleID = m.ID
	if widget.Title == "" {
		widget.Title = title
	}
	if !strings.HasPrefix(widget.ActionPath, "/m/"+m.ID+"/ui/") {
		widget.ActionPath = ""
		widget.ActionLabel = ""
	}
	return widget
}
