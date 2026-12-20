package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type classification struct {
	ID         string    `json:"id"`
	MessageID  string    `json:"message_id"`
	Subject    string    `json:"subject"`
	Category   string    `json:"category"`
	Labels     []string  `json:"labels"`
	Summary    string    `json:"summary"`
	Suspicious bool      `json:"suspicious"`
	Model      string    `json:"model"`
	Provider   string    `json:"provider"`
	LatencyMS  int64     `json:"latency_ms"`
	CreatedAt  time.Time `json:"created_at"`
}

func (s *service) loadHistory(ctx context.Context) error {
	if _, err := s.db.Exec(ctx, `CREATE TABLE IF NOT EXISTS sorter_history (
  seq BIGSERIAL PRIMARY KEY, entry JSONB NOT NULL
 )`); err != nil {
		return err
	}
	rows, err := s.db.Query(ctx, "SELECT entry FROM sorter_history ORDER BY seq DESC LIMIT $1", len(s.recent))
	if err != nil {
		return err
	}
	items, err := pgx.CollectRows(rows, pgx.RowTo[classification])
	if err != nil {
		return err
	}
	for i := len(items) - 1; i >= 0; i-- {
		s.remember(items[i])
	}
	return nil
}

func (s *service) remember(item classification) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recent[s.cursor] = item
	s.cursor = (s.cursor + 1) % len(s.recent)
}

func (s *service) recordClassification(ctx context.Context, item classification) error {
	item.ID = uuid.NewString()
	if item.Labels == nil {
		item.Labels = []string{}
	}
	s.remember(item)
	if s.db == nil {
		return nil
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		// Serialize retention even when two workers overlap during an upgrade.
		if _, err := tx.Exec(ctx, "LOCK TABLE sorter_history IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sorter_history(entry) VALUES($1)", item); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM sorter_history WHERE seq IN (SELECT seq FROM sorter_history ORDER BY seq DESC OFFSET $1)", len(s.recent))
		return err
	})
}

func (s *service) history() []classification {
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]classification, 0, len(s.recent))
	for i := range len(s.recent) {
		item := s.recent[(s.cursor+len(s.recent)-1-i)%len(s.recent)]
		if item.ID == "" {
			break
		}
		items = append(items, item)
	}
	return items
}

func (s *service) activity(w http.ResponseWriter, r *http.Request) {
	items := s.history()
	categories := map[string]int{}
	suspicious := 0
	for _, item := range items {
		if item.Suspicious {
			suspicious++
		} else {
			categories[item.Category]++
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"recent": items, "summary": map[string]any{"total": len(items), "suspicious": suspicious, "categories": categories}})
}
