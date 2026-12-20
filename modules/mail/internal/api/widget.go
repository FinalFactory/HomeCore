package api

import (
	"net/http"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

func (s *Server) widget(w http.ResponseWriter, r *http.Request) {
	widget := sdk.ModuleWidget{ModuleID: "core.mail", Title: "Mail Hub", Icon: "mail", Status: "ok", UpdatedAt: time.Now().UTC(), ActionPath: "/m/core.mail/ui/", ActionLabel: "Open Mail"}
	var accounts, unread, total string
	var errors []string
	err := s.db.QueryRow(r.Context(), `SELECT
 (SELECT count(*)::text FROM mail_accounts),
 count(*) FILTER(WHERE folder='INBOX' AND NOT is_read AND NOT is_archived)::text,count(*)::text,
 ARRAY(SELECT label || ' — ' || last_error FROM mail_accounts WHERE last_error<>'' ORDER BY label,id)
 FROM mail_messages WHERE NOT is_deleted`).Scan(&accounts, &unread, &total, &errors)
	if err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	widget.Metrics = []sdk.WidgetMetric{{Label: "Unread", Value: unread, Tone: "accent"}, {Label: "Accounts", Value: accounts}, {Label: "Total", Value: total}}
	for _, message := range errors {
		widget.Status = "warning"
		widget.Alerts = append(widget.Alerts, sdk.WidgetAlert{Level: "warning", Message: message})
	}
	writeJSON(w, 200, widget)
}
