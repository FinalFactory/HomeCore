package paypal

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestWindowsPaginationAndFX(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, 0, 65)
	expected := start
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/oauth2/token" {
			id, secret, ok := r.BasicAuth()
			if !ok || id != "client" || secret != "secret" || r.FormValue("grant_type") != "client_credentials" {
				t.Error("invalid OAuth")
			}
			fmt.Fprint(w, `{"access_token":"access"}`)
			return
		}
		if r.Method != "GET" || r.URL.Path != "/v1/reporting/transactions" || r.Header.Get("Authorization") != "Bearer access" {
			t.Error("invalid authorization")
		}
		q := r.URL.Query()
		from, _ := time.Parse(time.RFC3339, q.Get("start_date"))
		to, _ := time.Parse(time.RFC3339, q.Get("end_date"))
		if from != expected || to.Sub(from) > 31*24*time.Hour || to.After(end) {
			t.Error("bad range", from, to)
		}
		requests++
		if requests == 1 {
			fmt.Fprint(w, `{"total_pages":2,"transaction_details":[{"transaction_info":{"transaction_id":"USD1","paypal_reference_id":"order","transaction_event_code":"T0200","transaction_initiation_date":"2026-01-03T00:00:00Z","transaction_amount":{"currency_code":"USD","value":"-100.00"}}}]}`)
			return
		}
		expected = to.Add(time.Second)
		if requests == 2 {
			if q.Get("page") != "2" {
				t.Error("missed next page")
			}
			fmt.Fprint(w, `{"total_pages":2,"transaction_details":[{"transaction_info":{"transaction_id":"EUR2","paypal_reference_id":"order","transaction_event_code":"T0201","transaction_initiation_date":"2026-01-03T00:00:00Z","transaction_amount":{"currency_code":"EUR","value":"92.15"},"fee_amount":{"currency_code":"EUR","value":"-2.17"}}}]}`)
			return
		}
		fmt.Fprint(w, `{"total_pages":1,"transaction_details":[]}`)
	}))
	defer server.Close()
	data, err := (Client{server.URL, server.Client()}).Sync(context.Background(), "client", "secret", start, end)
	if err != nil || len(data) != 1 || len(data[0].Entries) != 1 || requests != 4 || expected != end.Add(time.Second) {
		t.Fatal(err, data, requests)
	}
	e := data[0].Entries[0]
	if e.Amount != 9215 || *e.Fee != -217 || e.Currency != "EUR" || *e.Original != -10000 || e.OriginalCurrency != "USD" || e.Rate != "0.92150000" {
		t.Fatal(e)
	}
}
