package api

import (
	"net/http/httptest"
	"testing"
)

func TestUnsignedRequest(t *testing.T) {
	r := httptest.NewRequest("GET", "/search", nil)
	r.Header.Set("X-HomeCore-User-Role", "admin")
	w := httptest.NewRecorder()
	Server{}.Routes(nil).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}
