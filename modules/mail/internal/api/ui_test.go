package api

import (
	"testing"

	"github.com/homecore/homecore/modules/mail/internal/testdb"
	"github.com/homecore/homecore/sdk/go/moduletest"
)

func TestUIAndWidget(t *testing.T) {
	s := Server{db: testdb.Pool(t)}
	if _, err := s.db.Exec(t.Context(), `UPDATE mail_accounts SET last_error='offline';
		INSERT INTO mail_messages(id,account_id,subject,folder) VALUES ('msg','a','Holzleiste','INBOX'),('sent','a','Reply','SENT')`); err != nil {
		t.Fatal(err)
	}
	widget := moduletest.CheckUI(t, "core.mail", s.Routes)
	if len(widget.Alerts) != 1 || len(widget.Metrics) != 3 || widget.Metrics[0].Value != "1" {
		t.Fatal(widget)
	}
}
