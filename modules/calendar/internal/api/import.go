package api

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/calendar/internal/ics"
	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
)

func (s Server) importICS(w http.ResponseWriter, r *http.Request) {
	const limit = 4 << 20
	var input struct {
		ICS        string `json:"ics"`
		CalendarID string `json:"calendar_id"`
	}
	var err error
	kind, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch kind {
	case "text/calendar":
		var raw []byte
		raw, err = io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
		input.ICS = string(raw)
		input.CalendarID = r.URL.Query().Get("calendar_id")
	case "application/json", "":
		err = sdk.DecodeJSON(w, r, limit, &input)
	default:
		http.Error(w, "use text/calendar or application/json", 415)
		return
	}
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || r.ContentLength > limit {
		http.Error(w, "calendar file exceeds 4 MiB", 413)
		return
	}
	if err != nil {
		http.Error(w, "invalid import body", 400)
		return
	}
	if input.CalendarID == "" {
		input.CalendarID = "default"
	}
	events, skipped, err := ics.Parse(input.ICS)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	total := len(events) + skipped
	imported := 0
	ctx := r.Context()
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var id string
		if err := tx.QueryRow(ctx, "SELECT id FROM calendar_calendars WHERE id=$1 FOR KEY SHARE", input.CalendarID).Scan(&id); err != nil {
			return err
		}
		for len(events) > 0 {
			batch := new(pgx.Batch)
			for _, e := range events[:min(500, len(events))] {
				if e.UID == "" {
					// UID-less exports still need a stable identity across imports.
					data, err := json.Marshal(e)
					if err != nil {
						return err
					}
					e.UID = fmt.Sprintf("%x@homecore", sha256.Sum256(data))
				}
				e.ID, e.CalendarID = uuid.NewString(), id
				batch.Queue(insertSQL+" ON CONFLICT DO NOTHING", eventArgs(&e)...)
			}
			result := tx.SendBatch(ctx, batch)
			for range batch.Len() {
				tag, err := result.Exec()
				if err != nil {
					result.Close()
					return err
				}
				imported += int(tag.RowsAffected())
			}
			if err := result.Close(); err != nil {
				return err
			}
			events = events[batch.Len():]
		}
		return nil
	})
	if err != nil {
		fail(w, err)
		return
	}
	write(w, 200, map[string]int{"imported": imported, "skipped": total - imported})
}
