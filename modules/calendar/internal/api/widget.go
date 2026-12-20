package api

import (
	"net/http"
	"time"

	sdk "github.com/homecore/homecore/sdk/go"
)

func (s *Server) widget(w http.ResponseWriter, r *http.Request) {
	widget := sdk.ModuleWidget{ModuleID: "core.calendar", Title: "Calendar", Icon: "calendar", Status: "ok", UpdatedAt: time.Now().UTC(), ActionPath: "/m/core.calendar/ui/", ActionLabel: "Open Calendar"}
	var today, week string
	err := s.DB.QueryRow(r.Context(), `SELECT
 count(*) FILTER(WHERE start_at < CURRENT_DATE+1 AND end_at > CURRENT_DATE)::text,
 count(*) FILTER(WHERE start_at >= now() AND start_at < now()+interval '7 days')::text,
 COALESCE((SELECT title FROM calendar_events WHERE start_at>=now() ORDER BY start_at,id LIMIT 1),'')
 FROM calendar_events WHERE end_at>CURRENT_DATE AND start_at<now()+interval '7 days'`).Scan(&today, &week, &widget.Summary)
	if err != nil {
		fail(w, err)
		return
	}
	if widget.Summary != "" {
		widget.Summary = "Next · " + widget.Summary
	}
	widget.Metrics = []sdk.WidgetMetric{{Label: "Today", Value: today, Tone: "accent"}, {Label: "Upcoming 7d", Value: week}}
	write(w, 200, widget)
}
