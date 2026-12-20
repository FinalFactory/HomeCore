package api

import (
	"encoding/json"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/imapworker"
	"github.com/homecore/homecore/modules/mail/internal/rules"
	mailsmtp "github.com/homecore/homecore/modules/mail/internal/smtp"
)

func TestAttachmentAndTrash(t *testing.T) {
	s, call := testServer(t)
	s.blobDir = t.TempDir()
	sha := strings.Repeat("a", 64)
	if err := os.Mkdir(filepath.Join(s.blobDir, "aa"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.blobDir, "aa", sha), []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := s.db.Exec(t.Context(), `INSERT INTO mail_messages(id,account_id,imap_uid,is_starred,has_attachments,from_name) VALUES('msg','a',1,true,true,'Holzleiste'),('other','a',2,false,false,'')`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(t.Context(), `INSERT INTO mail_attachments VALUES('att','msg',$1,'text/html',4,$2)`, "../file.html", sha)
	if err != nil {
		t.Fatal(err)
	}
	const path = "/messages/msg"
	const att = path + "/attachments/att"
	detail := call("GET", path, nil, 200).Body.String()
	for _, want := range []string{`"attachments":[{`, `"id":"att"`, `"filename":"file.html"`, `"content_type":"text/html"`, `"size_bytes":4`, `"is_deleted":false`} {
		if !strings.Contains(detail, want) || strings.Contains(detail, sha) {
			t.Fatal(detail)
		}
	}
	w := call("GET", att, nil, 200)
	disposition, p, err := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if err != nil || disposition != "attachment" || p["filename"] != "file.html" || w.Header().Get("Content-Security-Policy") != "sandbox" || w.Header().Get("X-Content-Type-Options") != "nosniff" || w.Body.String() != "data" {
		t.Fatal(w.Header(), w.Body.String())
	}
	call("GET", "/messages/other/attachments/att", nil, 404)
	for _, bad := range []string{"", "..", sha[:63], "../" + sha[3:], strings.Repeat("g", 64), sha + "0", strings.Repeat("b", 64)} {
		if _, err := s.db.Exec(t.Context(), "UPDATE mail_attachments SET blob_sha=$1", bad); err != nil {
			t.Fatal(err)
		}
		call("GET", att, nil, 404)
	}
	check := func(view string, found bool) {
		t.Helper()
		got := call("GET", "/messages?q=holz&view="+view, nil, 200).Body.String()
		if strings.Contains(got, `"id":"msg"`) != found {
			t.Fatal(view, got)
		}
	}
	check("inbox", true)
	check("trash", false)
	call("PATCH", path, map[string]any{"is_deleted": true, "labels": []string{"work"}}, 200)
	for _, v := range []string{"all", "starred", "inbox", "archived", "sent"} {
		check(v, false)
	}
	check("trash", true)
	if !strings.Contains(call("GET", path, nil, 200).Body.String(), `"is_deleted":true`) {
		t.Fatal("missing trash flag")
	}
	call("PATCH", path, map[string]any{"is_deleted": false, "is_read": true, "labels": []string{}}, 200)
	check("all", true)
	check("starred", true)
	call("PATCH", path, map[string]bool{"is_deleted": true}, 200)
	call("DELETE", path, nil, 200)
	call("GET", path, nil, 404)
	call("DELETE", path, nil, 404)
	var n int
	if err := s.db.QueryRow(t.Context(), "SELECT count(*) FROM mail_attachments").Scan(&n); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}

func TestEditAccount(t *testing.T) {
	s, call := testServer(t)
	const path = "/accounts/a"
	call("PUT", path, map[string]string{"provider_id": "gmail", "sync_mode": "pull_only", "label": "Edited", "color": "#012abc", "password": ""}, 200)
	var label, color, provider, host, user, mode, enc string
	read := func() {
		if err := s.db.QueryRow(t.Context(), "SELECT label,color,provider_id,imap_host,username,sync_mode,password_enc FROM mail_accounts WHERE id='a'").Scan(&label, &color, &provider, &host, &user, &mode, &enc); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if label != "Edited" || color != "#012abc" || provider != "gmail" || host != "imap.gmail.com" || user != "a@example.org" || mode != "pull_only" || enc != "invalid" {
		t.Fatal("incorrect provider, overrides or password")
	}
	call("PUT", path, map[string]string{"password": "replacement"}, 200)
	read()
	if plain, err := s.box.Decrypt(enc); err != nil || plain != "replacement" || mode != "pull_only" || label != "Edited" {
		t.Fatal("password update failed")
	}
	for _, in := range []map[string]string{{"provider_id": "missing"}, {"color": "red;background:url()"}, {"sync_mode": "bad"}, {"label": "x\r\ny"}} {
		call("PUT", path, in, 400)
	}
	call("PUT", "/accounts/missing", map[string]string{"label": "x"}, 404)
}

func TestSyncAll(t *testing.T) {
	s, call := testServer(t)
	// Both test credentials are deliberately invalid, so no worker can dial.
	_, err := s.db.Exec(t.Context(), `INSERT INTO mail_accounts
		(id,label,email_address,imap_host,smtp_host,username,password_enc,enabled)
		VALUES ('disabled','B','b@example.org','imap.example.org','smtp.example.org','b','invalid',false)`)
	if err != nil {
		t.Fatal(err)
	}
	s.workers = imapworker.NewManager(t.Context(), s.db, s.box, nil, t.TempDir())
	defer s.workers.StopAll()
	if got := strings.TrimSpace(call("POST", "/sync-all", nil, 202).Body.String()); got != `{"syncing":1}` {
		t.Fatalf("unexpected worker count %s", got)
	}
	if _, err := s.db.Exec(t.Context(), "UPDATE mail_accounts SET enabled=false"); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(call("POST", "/sync-all", nil, 202).Body.String()); got != `{"syncing":0}` {
		t.Fatalf("disabled account was included %s", got)
	}
}

func TestEditRule(t *testing.T) {
	_, call := testServer(t)
	r := rules.Rule{Name: "Shipments", Enabled: true, Priority: 2, MatchMode: "any", Conditions: []rules.Condition{{Field: "subject", Operator: "contains", Value: "parcel"}}, Actions: rules.Actions{Star: true}}
	if err := json.Unmarshal(call("POST", "/rules", r, 201).Body.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	path := "/rules/" + r.ID
	call("PUT", path, map[string]bool{"enabled": false}, 200)
	read := func() rules.Rule {
		var result struct{ Rules []rules.Rule }
		if err := json.Unmarshal(call("GET", "/rules", nil, 200).Body.Bytes(), &result); err != nil || len(result.Rules) != 1 {
			t.Fatal(err, result)
		}
		return result.Rules[0]
	}
	if got := read(); got.Enabled || !got.Actions.Star || got.Priority != 2 {
		t.Fatal(got)
	}
	r.Name = "Attachments"
	r.MatchMode = "none"
	r.Conditions = []rules.Condition{{Field: "has_attachment", Operator: "is_true"}}
	r.Actions = rules.Actions{Archive: true}
	call("PUT", path, r, 200)
	if got := read(); got.Name != r.Name || !got.Enabled || got.MatchMode != "none" || got.Actions.Star || !got.Actions.Archive {
		t.Fatal(got)
	}
	call("PUT", "/rules/missing", r, 404)
	r.Conditions = []rules.Condition{{Field: "body", Operator: "regex", Value: "["}}
	call("PUT", path, r, 400)
	call("POST", "/rules", r, 400)
	call("DELETE", path, nil, 200)
}

func TestSendAttachments(t *testing.T) {
	s, call := testServer(t)
	s.blobDir = t.TempDir()
	call("PUT", "/accounts/a", map[string]string{"password": "test"}, 200)
	submitted := 0
	s.submit = func(acc mailsmtp.AccountConfig, msg mailsmtp.OutgoingMessage) (string, error) {
		submitted++
		if len(msg.Attachments) != 1 || msg.Attachments[0].Filename != "a.txt" || string(msg.Attachments[0].Data) != "data" {
			t.Fatal("invalid outgoing file")
		}
		return "<id@example.org>", nil
	}
	payload := map[string]any{"account_id": "a", "to": []string{"to@example.org"}, "attachments": []map[string]string{{"filename": "../a.txt", "content_type": "text/plain", "data_base64": "ZGF0YQ=="}}}
	var sent struct{ ID string }
	if err := json.Unmarshal(call("POST", "/send", payload, 200).Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	var detail struct {
		Attachments    []attachmentDTO
		HasAttachments bool `json:"has_attachments"`
	}
	url := "/messages/" + sent.ID
	if err := json.Unmarshal(call("GET", url, nil, 200).Body.Bytes(), &detail); err != nil || len(detail.Attachments) != 1 || !detail.HasAttachments {
		t.Fatal(detail, err)
	}
	if call("GET", url+"/attachments/"+detail.Attachments[0].ID, nil, 200).Body.String() != "data" {
		t.Fatal("bad sent copy")
	}
	payload["attachments"] = []map[string]string{{"data_base64": "!"}}
	call("POST", "/send", payload, 400)
	payload["attachments"] = []mailsmtp.Attachment{{Data: make([]byte, 10<<20)}, {Data: []byte{1}}}
	call("POST", "/send", payload, 400)
	if submitted != 1 {
		t.Fatal("submitted rejected payload")
	}
}
