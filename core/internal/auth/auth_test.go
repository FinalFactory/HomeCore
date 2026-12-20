package auth

import (
	"net/http/httptest"
	"testing"
)

func TestNoQueryToken(t *testing.T) {
	r := httptest.NewRequest("GET", "/?token=leak", nil)
	if ExtractToken(r) != "" {
		t.Error("accepted a query token")
	}
	r.Header.Set("Cookie", "homecore_session=valid")
	if ExtractToken(r) != "valid" {
		t.Error("query overrode cookie")
	}
	r.Header.Set("Authorization", "Bearer mobile")
	if ExtractToken(r) != "mobile" {
		t.Error("expected bearer token")
	}
}
