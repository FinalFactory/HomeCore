package bus

import (
	"testing"

	sdk "github.com/homecore/homecore/sdk/go"
)

func TestUpgradeExistingStream(t *testing.T) {
	dir := t.TempDir()
	start := func() *Bus {
		t.Helper()
		b, err := StartEmbedded("127.0.0.1", -1, dir)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	old := start()
	func() {
		defer old.Close()
		info, err := old.JS.StreamInfo(sdk.StreamName)
		if err != nil {
			t.Fatal(err)
		}
		cfg := info.Config
		cfg.Subjects = []string{"mail.>", "custom.>"}
		if _, err = old.JS.UpdateStream(&cfg); err != nil {
			t.Fatal(err)
		}
		if _, err = old.JS.Publish("custom.saved", []byte("existing")); err != nil {
			t.Fatal(err)
		}
	}()
	next := start()
	defer next.Close()
	msg, err := next.JS.GetLastMsg(sdk.StreamName, "custom.saved")
	if err != nil || string(msg.Data) != "existing" {
		t.Fatal("existing data lost", err)
	}
	for _, subject := range []string{"custom.updated", sdk.SubjectMailReceived, sdk.SubjectFinanceTxIngested, sdk.SubjectAccountingAuditAlert, sdk.SubjectAssistantConsentRequired} {
		if _, err = next.JS.Publish(subject, []byte("{}")); err != nil {
			t.Error(subject, err)
		}
	}
}
