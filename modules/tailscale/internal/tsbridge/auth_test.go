package tsbridge

import (
	"net/http/httptest"
	"testing"
)

func TestUnsignedRequest(t *testing.T) {
	b, _ := New("http://core:8080", "")
	r := httptest.NewRequest("GET", "/status", nil)
	r.Header.Set("X-HomeCore-User-Role", "admin")
	w := httptest.NewRecorder()
	b.Routes(nil).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}
