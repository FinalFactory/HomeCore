package vault

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/homecore/homecore/modules/accounting/internal/db"
)

type Vault string

var unsafe = regexp.MustCompile("[^a-zA-Z0-9._-]+")

func Hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func (v Vault) Read(rel, hash string) ([]byte, error) {
	root, e := os.OpenRoot(string(v))
	if e != nil {
		return nil, e
	}
	defer root.Close()
	b, e := root.ReadFile(rel)
	if e != nil {
		return nil, e
	}
	if Hash(b) != hash {
		return nil, fmt.Errorf("vault SHA-256 mismatch: %s", hash)
	}
	return b, nil
}

func (v Vault) Store(data []byte, name string, at time.Time) (string, string, error) {
	h := Hash(data)
	safe := unsafe.ReplaceAllString(filepath.Base(strings.ReplaceAll(name, "\\", "/")), "_")
	if len(safe) > 150 {
		safe = safe[len(safe)-150:]
	}
	dir := at.Format("2006/01")
	rel := dir + "/" + h + "_" + safe
	if e := os.MkdirAll(string(v), 0700); e != nil {
		return "", "", e
	}
	root, e := os.OpenRoot(string(v))
	if e != nil {
		return "", "", e
	}
	defer root.Close()
	if e = root.MkdirAll(dir, 0700); e != nil {
		return "", "", e
	}
	tmp := dir + "/" + uuid.NewString()
	f, e := root.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return "", "", e
	}
	defer root.Remove(tmp)
	if _, e = f.Write(data); e == nil {
		e = f.Sync()
	}
	if e == nil {
		e = f.Chmod(0444)
	}
	if err := f.Close(); e == nil {
		e = err
	}
	if e != nil {
		return "", "", e
	}
	if e = root.Link(tmp, rel); e != nil && !os.IsExist(e) {
		return "", "", e
	}
	_, e = v.Read(rel, h)
	return rel, h, e
}

func (v Vault) Register(ctx context.Context, q db.Query, data []byte, name, mime, format, source, mail, rel, h string, parsed any) (string, bool, error) {
	var id string
	var fresh bool
	e := q.QueryRow(ctx, `with added as (insert into acc.documents(pseudonym_doc_code,source,source_mail_id,original_filename,mime_type,format,sha256,size_bytes,vault_rel_path,parsed_einvoice_json)
 values($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) on conflict(sha256) do nothing returning id)
 select id,true from added union all select id,false from acc.documents where sha256=$7 limit 1`, "DOC_"+uuid.NewString(), source, mail, name, mime, format, h, len(data), rel, parsed).Scan(&id, &fresh)
	return id, fresh, e
}

func (v Vault) Fetch(ctx context.Context, q db.Query, id string) ([]byte, string, string, error) {
	var rel, h, name, mime string
	if e := q.QueryRow(ctx, "select vault_rel_path,sha256,original_filename,mime_type from acc.documents where id=$1", id).Scan(&rel, &h, &name, &mime); e != nil {
		return nil, "", "", e
	}
	b, e := v.Read(rel, h)
	return b, name, mime, e
}
