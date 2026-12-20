package tsbridge

import (
	"encoding/json"
	"net/http"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

func (b *Bridge) widget(w http.ResponseWriter, r *http.Request) {
	widget := sdk.ModuleWidget{ModuleID: "core.tailscale", Title: "Tailscale", Icon: "tailscale", Status: "ok", UpdatedAt: time.Now().UTC()}
	status := b.Status()
	widget.StatusText = status.State
	widget.Summary = status.URL
	if status.State != "connected" {
		widget.Status = "warning"
		widget.Alerts = []sdk.WidgetAlert{{Level: "warning", Message: "Remote access is offline. Check the Tailscale connection."}}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(widget)
}
