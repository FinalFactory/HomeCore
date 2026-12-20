package api

import (
	"context"
	"errors"
	"mime"
	"net/http"

	"github.com/homecore/homecore/modules/mail/internal/blob"
	"github.com/jackc/pgx/v5"
)

type attachmentDTO struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type"`
	SizeBytes   int64  `json:"size_bytes"`
}

func (s *Server) attachments(ctx context.Context, id string) ([]attachmentDTO, error) {
	rows, err := s.db.Query(ctx, "SELECT id,filename,content_type,size_bytes FROM mail_attachments WHERE message_id=$1 ORDER BY filename,id", id)
	if err != nil {
		return nil, err
	}
	items, err := pgx.CollectRows(rows, pgx.RowToStructByPos[attachmentDTO])
	for i := range items {
		items[i].Filename = blob.Filename(items[i].Filename)
	}
	return items, err
}

func (s *Server) handleAttachment(w http.ResponseWriter, r *http.Request) {
	var name, hash, contentType string
	err := s.db.QueryRow(r.Context(), `SELECT filename,blob_sha,content_type FROM mail_attachments
 WHERE message_id=$1 AND id=$2`, r.PathValue("id"), r.PathValue("attID")).Scan(&name, &hash, &contentType)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeErr(w, 404, "attachment not found")
		} else {
			writeErr(w, 500, "mail unavailable")
		}
		return
	}
	file, err := blob.Open(s.blobDir, hash)
	if err != nil {
		writeErr(w, 404, "attachment unavailable")
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		writeErr(w, 404, "attachment unavailable")
		return
	}
	name = blob.Filename(name)
	typ, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		typ = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", typ)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, name, info.ModTime(), file)
}

func (s *Server) handleDeleteMessage(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	// The foreign key removes attachment references. Blobs may still be shared.
	tag, err := s.db.Exec(r.Context(), "DELETE FROM mail_messages WHERE id=$1", id)
	if err != nil {
		writeErr(w, 500, "mail unavailable")
		return
	}
	if tag.RowsAffected() == 0 {
		writeErr(w, 404, "message not found")
		return
	}
	writeJSON(w, 200, map[string]string{"deleted": id})
}
