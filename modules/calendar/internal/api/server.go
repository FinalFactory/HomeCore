package api

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/calendar/internal/ics"
	"github.com/homecore/homecore/modules/calendar/internal/ui"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/homecore/homecore/sdk/go/moduleui"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations.sql
var migrations string

type Server struct{ DB *pgxpool.Pool }

func (s Server) Migrate(ctx context.Context) error {
	_, err := s.DB.Exec(ctx, migrations)
	return err
}

func (s Server) Routes(keys *sdk.PublicKeyProvider) http.Handler {
	mux := http.NewServeMux()
	moduleui.Mount(mux, ui.Assets)
	mux.HandleFunc("GET /widget", s.widget)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	mux.HandleFunc("GET /calendars", s.calendars)
	mux.HandleFunc("POST /calendars", s.addCalendar)
	mux.HandleFunc("PATCH /calendars/{id}", s.updateCalendar)
	mux.HandleFunc("DELETE /calendars/{id}", s.deleteCalendar)
	mux.HandleFunc("POST /import.ics", s.importICS)
	mux.HandleFunc("GET /events/{id}", s.event)
	mux.HandleFunc("GET /events", s.events)
	mux.HandleFunc("GET /export.ics", s.events)
	mux.HandleFunc("POST /events", s.addEvent)
	mux.HandleFunc("PUT /events/{id}", s.updateEvent)
	mux.HandleFunc("PATCH /events/{id}", s.updateEvent)
	mux.HandleFunc("DELETE /events/{id}", s.deleteEvent)
	mux.HandleFunc("GET /search", s.search)
	return sdk.RequireModuleEd25519(keys, "core.calendar", sdk.ServiceRoutes(mux, map[string]string{
		"GET /calendars": "calendar:read", "GET /events": "calendar:read", "GET /events/{id}": "calendar:read", "GET /search": "calendar:read",
		"POST /events": "calendar:write", "PATCH /events/{id}": "calendar:write", "PUT /events/{id}": "calendar:write",
	}))
}

func write(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func read(w http.ResponseWriter, r *http.Request, v any) bool {
	if sdk.DecodeJSON(w, r, 1<<20, v) != nil {
		http.Error(w, "invalid JSON", 400)
		return false
	}
	return true
}

func fail(w http.ResponseWriter, err error) {
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		http.Error(w, "calendar or event not found", 404)
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		http.Error(w, "event already exists in this calendar", 409)
	case errors.As(err, &pgErr) && (pgErr.Code == "23503" || pgErr.Code == "23514" || pgErr.Code == "22021"):
		http.Error(w, "invalid calendar or event", 400)
	default:
		log.Printf("calendar query failed: %v", err)
		http.Error(w, "calendar unavailable", 500)
	}
}

type calendar struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Color      string `json:"color"`
	EventCount int64  `json:"event_count"`
}

func (s Server) calendars(w http.ResponseWriter, r *http.Request) {
	rows, err := s.DB.Query(r.Context(), `SELECT c.id,c.name,c.color,count(e.id) FROM calendar_calendars c
 LEFT JOIN calendar_events e ON e.calendar_id=c.id GROUP BY c.id ORDER BY c.name,c.id`)
	if err != nil {
		fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[calendar])
	if err != nil {
		fail(w, err)
		return
	}
	write(w, 200, map[string]any{"calendars": list})
}

var colorPattern = regexp.MustCompile("^#[a-fA-F0-9]{6}$")

func (s Server) addCalendar(w http.ResponseWriter, r *http.Request) {
	var input struct{ Name, Color string }
	if !read(w, r, &input) {
		return
	}
	c := calendar{ID: uuid.NewString(), Name: strings.TrimSpace(input.Name), Color: input.Color}
	if c.Color == "" {
		c.Color = "#387858"
	}
	if c.Name == "" || !colorPattern.MatchString(c.Color) {
		http.Error(w, "name and hex color required", 400)
		return
	}
	if _, err := s.DB.Exec(r.Context(), "INSERT INTO calendar_calendars(id,name,color) VALUES($1,$2,$3)", c.ID, c.Name, c.Color); err != nil {
		fail(w, err)
		return
	}
	write(w, 201, c)
}

func (s Server) updateCalendar(w http.ResponseWriter, r *http.Request) {
	var patch struct{ Name, Color *string }
	if !read(w, r, &patch) {
		return
	}
	if patch.Name != nil {
		*patch.Name = strings.TrimSpace(*patch.Name)
	}
	if (patch.Name == nil && patch.Color == nil) || (patch.Name != nil && *patch.Name == "") || (patch.Color != nil && !colorPattern.MatchString(*patch.Color)) {
		http.Error(w, "provide a name or hex color", 400)
		return
	}
	var c calendar
	err := s.DB.QueryRow(r.Context(), `UPDATE calendar_calendars c SET name=coalesce($2,name),color=coalesce($3,color) WHERE id=$1
 RETURNING id,name,color,(SELECT count(*) FROM calendar_events WHERE calendar_id=c.id)`, r.PathValue("id"), patch.Name, patch.Color).Scan(&c.ID, &c.Name, &c.Color, &c.EventCount)
	if err != nil {
		fail(w, err)
		return
	}
	write(w, 200, c)
}

func (s Server) deleteCalendar(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if id == "default" {
		http.Error(w, "cannot delete the default calendar", 400)
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// Block new references while deleting the calendar and its events.
		if err := tx.QueryRow(ctx, "SELECT id FROM calendar_calendars WHERE id=$1 FOR UPDATE", id).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM calendar_events WHERE calendar_id=$1", id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM calendar_calendars WHERE id=$1", id)
		return err
	})
	if err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(204)
}

const fields = "id,calendar_id,title,location,description,start_at,end_at,updated_at,all_day,uid"

func scanEvent(row pgx.Row, e *ics.Event) error {
	return row.Scan(&e.ID, &e.CalendarID, &e.Title, &e.Location, &e.Description, &e.Start, &e.End, &e.Updated, &e.AllDay, &e.UID)
}

func (s Server) event(w http.ResponseWriter, r *http.Request) {
	var e ics.Event
	if err := scanEvent(s.DB.QueryRow(r.Context(), "SELECT "+fields+" FROM calendar_events WHERE id=$1", r.PathValue("id")), &e); err != nil {
		fail(w, err)
		return
	}
	write(w, 200, e)
}

func bounds(raw string) (*time.Time, error) {
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		t, err = time.Parse(time.DateOnly, raw)
	}
	return &t, err
}

func (s Server) events(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	from, a := bounds(q.Get("from"))
	to, b := bounds(q.Get("to"))
	if a != nil || b != nil || (from != nil && to != nil && !from.Before(*to)) {
		http.Error(w, "invalid date range", 400)
		return
	}
	rows, err := s.DB.Query(r.Context(), `SELECT `+fields+` FROM calendar_events
 WHERE ($1::timestamptz IS NULL OR end_at > $1) AND ($2::timestamptz IS NULL OR start_at < $2)
 AND ($3='' OR calendar_id=$3) ORDER BY start_at,id`, from, to, q.Get("calendar_id"))
	if err != nil {
		fail(w, err)
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ics.Event])
	if err != nil {
		fail(w, err)
		return
	}
	if r.URL.Path == "/export.ics" {
		w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="homecore.ics"`)
		if err = ics.Write(w, list); err != nil {
			log.Print("calendar export interrupted")
		}
		return
	}
	write(w, 200, map[string]any{"events": list})
}

type changes struct {
	CalendarID  *string    `json:"calendar_id"`
	Title       *string    `json:"title"`
	Location    *string    `json:"location"`
	Description *string    `json:"description"`
	Start       *time.Time `json:"start_iso"`
	End         *time.Time `json:"end_iso"`
	AllDay      *bool      `json:"all_day"`
}

func (c changes) apply(e *ics.Event) bool {
	if c.CalendarID != nil {
		e.CalendarID = *c.CalendarID
	}
	if c.Title != nil {
		e.Title = strings.TrimSpace(*c.Title)
	}
	if c.Location != nil {
		e.Location = *c.Location
	}
	if c.Description != nil {
		e.Description = *c.Description
	}
	if c.Start != nil {
		e.Start = c.Start.UTC()
	}
	if c.End != nil {
		e.End = c.End.UTC()
	}
	if c.AllDay != nil {
		e.AllDay = *c.AllDay
	}
	if e.AllDay && (!e.Start.Equal(e.Start.Truncate(24*time.Hour)) || !e.End.Equal(e.End.Truncate(24*time.Hour))) {
		return false
	}
	return e.CalendarID != "" && e.Title != "" && !e.Start.IsZero() && e.Start.Year() > 0 && e.End.Year() <= 9999 && e.End.Truncate(time.Second).After(e.Start.Truncate(time.Second)) && !strings.ContainsRune(e.Title+e.Description+e.Location+e.CalendarID, 0)
}

func newEvent(c changes) (ics.Event, bool) {
	e := ics.Event{ID: uuid.NewString(), CalendarID: "default"}
	valid := c.apply(&e)
	return e, valid
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func insert(ctx context.Context, db querier, e *ics.Event) error {
	return db.QueryRow(ctx, insertSQL+" RETURNING updated_at", eventArgs(e)...).Scan(&e.Updated)
}

const insertSQL = `INSERT INTO calendar_events(id,calendar_id,title,location,description,start_at,end_at,all_day,uid)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`

func eventArgs(e *ics.Event) []any {
	return []any{e.ID, e.CalendarID, e.Title, e.Location, e.Description, e.Start, e.End, e.AllDay, e.UID}
}

func (s Server) addEvent(w http.ResponseWriter, r *http.Request) {
	var c changes
	if !read(w, r, &c) {
		return
	}
	e, valid := newEvent(c)
	if !valid {
		http.Error(w, "title and ordered start_iso and end_iso required", 400)
		return
	}
	if err := insert(r.Context(), s.DB, &e); err != nil {
		fail(w, err)
		return
	}
	write(w, 201, e)
}

var errInvalid = errors.New("invalid calendar event")

func (s Server) updateEvent(w http.ResponseWriter, r *http.Request) {
	var c changes
	if !read(w, r, &c) {
		return
	}
	if c == (changes{}) {
		http.Error(w, "empty patch", 400)
		return
	}
	ctx := r.Context()
	var e ics.Event
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		row := tx.QueryRow(ctx, "SELECT "+fields+" FROM calendar_events WHERE id=$1 FOR UPDATE", r.PathValue("id"))
		if err := scanEvent(row, &e); err != nil {
			return err
		}
		if !c.apply(&e) {
			return errInvalid
		}
		return tx.QueryRow(ctx, `UPDATE calendar_events SET calendar_id=$2,title=$3,location=$4,
 description=$5,start_at=$6,end_at=$7,all_day=$8,updated_at=now() WHERE id=$1 RETURNING updated_at`,
			e.ID, e.CalendarID, e.Title, e.Location, e.Description, e.Start, e.End, e.AllDay).Scan(&e.Updated)
	})
	if errors.Is(err, errInvalid) {
		http.Error(w, err.Error(), 400)
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	write(w, 200, e)
}

func (s Server) deleteEvent(w http.ResponseWriter, r *http.Request) {
	result, err := s.DB.Exec(r.Context(), "DELETE FROM calendar_events WHERE id=$1", r.PathValue("id"))
	if err != nil {
		fail(w, err)
		return
	}
	if result.RowsAffected() == 0 {
		fail(w, pgx.ErrNoRows)
		return
	}
	w.WriteHeader(204)
}

func (s Server) search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := sdk.SearchResponse{Query: q, Results: []sdk.SearchResult{}}
	if q != "" {
		pattern := sdk.LikePattern(q)
		rows, err := s.DB.Query(r.Context(), `SELECT id,title,location,left(description,200),start_at,
 greatest(similarity(title,$1),similarity(location,$1),similarity(description,$1)) AS score
 FROM calendar_events WHERE title ILIKE $2 OR location ILIKE $2 OR description ILIKE $2
 ORDER BY score DESC,start_at DESC LIMIT 50`, q, pattern)
		if err != nil {
			fail(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			item := sdk.SearchResult{ModuleID: "core.calendar"}
			if err = rows.Scan(&item.ItemID, &item.Title, &item.Subtitle, &item.Snippet, &item.Timestamp, &item.Score); err != nil {
				fail(w, err)
				return
			}
			item.DeepLink = "homecore://calendar/event/" + item.ItemID
			out.Results = append(out.Results, item)
		}
		if err = rows.Err(); err != nil {
			fail(w, err)
			return
		}
	}
	write(w, 200, out)
}
