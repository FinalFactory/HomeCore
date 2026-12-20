package tsbridge

import (
	"testing"

	"github.com/homecore/homecore/sdk/go/moduletest"
)

func TestUIAndWidget(t *testing.T) {
	b, err := New("http://core:8080", "")
	if err != nil {
		t.Fatal(err)
	}
	widget := moduletest.CheckUI(t, "core.tailscale", b.Routes)
	if widget.StatusText != "standby" || len(widget.Alerts) == 0 {
		t.Fatal(widget)
	}
}
