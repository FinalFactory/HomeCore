package main

import (
	"net/http/httptest"
	"testing"
)

func TestUnsignedRequest(t *testing.T) {
	s := service{}
	r := httptest.NewRequest("GET", "/status", nil)
	r.Header.Set("X-HomeCore-User-Role", "admin")
	w := httptest.NewRecorder()
	s.routes(nil).ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}
