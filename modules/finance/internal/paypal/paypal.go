package paypal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/finance/internal/importer"
	"github.com/homecore/homecore/modules/finance/internal/ingest"
)

const Live = "https://api-m.paypal.com"

var ErrAuth = errors.New("PayPal authorization rejected")

type Client struct {
	Base string
	HTTP *http.Client
}

type money struct {
	Value    string
	Currency string `json:"currency_code"`
}

type detail struct {
	Info struct {
		ID      string `json:"transaction_id"`
		Ref     string `json:"paypal_reference_id"`
		Code    string `json:"transaction_event_code"`
		Status  string `json:"transaction_status"`
		Date    string `json:"transaction_initiation_date"`
		Purpose string `json:"transaction_subject"`
		Amount  money  `json:"transaction_amount"`
		Fee     money  `json:"fee_amount"`
		Balance money  `json:"ending_balance"`
	} `json:"transaction_info"`
	Payer struct {
		Name struct {
			Full string `json:"alternate_full_name"`
		} `json:"payer_name"`
	} `json:"payer_info"`
}

func (c Client) do(req *http.Request, target any) error {
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return errors.New("PayPal unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 400 && req.Method == "POST" {
		return ErrAuth
	}
	if resp.StatusCode != 200 {
		return errors.New("PayPal request rejected")
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(target)
}

func (c Client) Sync(ctx context.Context, id, secret string, start, end time.Time) ([]ingest.Account, error) {
	req, err := http.NewRequestWithContext(ctx, "POST", c.Base+"/v1/oauth2/token", strings.NewReader("grant_type=client_credentials"))
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(id, secret)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var auth struct {
		Token string `json:"access_token"`
	}
	if err = c.do(req, &auth); err != nil {
		return nil, err
	}
	if auth.Token == "" {
		return nil, ErrAuth
	}
	var rows []detail
	for start.Before(end) {
		stop := start.Add(31*24*time.Hour - time.Second)
		if stop.After(end) {
			stop = end
		}
		for page := 1; ; page++ {
			q := url.Values{"start_date": {start.UTC().Format(time.RFC3339)}, "end_date": {stop.UTC().Format(time.RFC3339)}, "page": {strconv.Itoa(page)}, "page_size": {"500"}, "fields": {"all"}}
			req, err = http.NewRequestWithContext(ctx, "GET", c.Base+"/v1/reporting/transactions?"+q.Encode(), nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+auth.Token)
			var data struct {
				Rows  []detail `json:"transaction_details"`
				Pages int      `json:"total_pages"`
			}
			if err = c.do(req, &data); err != nil {
				return nil, err
			}
			rows = append(rows, data.Rows...)
			if page >= data.Pages {
				break
			}
		}
		start = stop.Add(time.Second)
	}
	return reconcile(rows)
}

// Conversion legs can be on different pages or either side of a window.
// Match only linked currencies, retaining the settlement leg and its gross fee.
func reconcile(rows []detail) ([]ingest.Account, error) {
	groups := map[string][]int{}
	entries := make([]ingest.Entry, len(rows))
	balances := map[string]*int64{}
	dates := map[string]string{}
	for i, row := range rows {
		d := row.Info
		if d.Status == "D" || d.Status == "V" {
			continue
		}
		stamp, err := time.Parse(time.RFC3339, d.Date)
		if err != nil {
			return nil, err
		}
		n, err := importer.Cents(d.Amount.Value)
		if err != nil {
			return nil, err
		}
		e := ingest.Entry{Reference: d.ID, Date: stamp.Format(time.DateOnly), Status: "booked", Amount: n, Currency: d.Amount.Currency, Name: row.Payer.Name.Full, Purpose: d.Purpose}
		if d.Status == "P" {
			e.Status = "pending"
		}
		if d.Fee.Value != "" {
			v, err := importer.Cents(d.Fee.Value)
			if err != nil {
				return nil, err
			}
			e.Fee = &v
		}
		if d.Balance.Value != "" && d.Date >= dates[e.Currency] && d.Balance.Currency == e.Currency {
			v, err := importer.Cents(d.Balance.Value)
			if err != nil {
				return nil, err
			}
			balances[e.Currency] = &v
			dates[e.Currency] = d.Date
		}
		entries[i] = e
		if strings.HasPrefix(d.Code, "T02") {
			key := d.Ref
			if key == "" {
				key = d.ID
			}
			if key != "" {
				groups[key] = append(groups[key], i)
			}
		}
	}
	for key, g := range groups {
		if len(g) != 2 {
			continue
		}
		a, b := &entries[g[0]], &entries[g[1]]
		if a.Currency == b.Currency || a.Amount == 0 || b.Amount == 0 || (a.Amount > 0) == (b.Amount > 0) {
			continue
		}
		if a.Currency == "EUR" || b.Currency != "EUR" && b.Amount < 0 {
			a, b = b, a
		}
		v := a.Amount
		b.Original = &v
		b.OriginalCurrency = a.Currency
		b.Rate = new(big.Rat).Abs(big.NewRat(b.Amount, a.Amount)).FloatString(8)
		if b.Fee == nil && a.Fee != nil {
			b.Fee = converted(*a.Fee, b.Amount, a.Amount)
		}
		for j := range entries {
			base := &entries[j]
			if base == a || base == b || base.Reference != key || base.Currency != a.Currency || base.Amount != -a.Amount {
				continue
			}
			b.Reference = base.Reference
			b.Name = base.Name
			b.Purpose = base.Purpose
			v = base.Amount
			if base.Fee != nil {
				b.Fee = converted(*base.Fee, b.Amount, a.Amount)
			}
			base.Currency = ""
			break
		}
		a.Currency = ""
	}
	accounts := map[string]*ingest.Account{}
	for _, e := range entries {
		if e.Currency == "" {
			continue
		}
		a := accounts[e.Currency]
		if a == nil {
			a = &ingest.Account{ID: "paypal-" + e.Currency, Currency: e.Currency, Balance: balances[e.Currency]}
			accounts[e.Currency] = a
		}
		a.Entries = append(a.Entries, e)
	}
	var out []ingest.Account
	for _, a := range accounts {
		out = append(out, *a)
	}
	return out, nil
}

func converted(fee, to, from int64) *int64 {
	rate := new(big.Rat).Abs(big.NewRat(to, from))
	v, _ := strconv.ParseInt(rate.Mul(rate, big.NewRat(fee, 1)).FloatString(0), 10, 64)
	return &v
}
