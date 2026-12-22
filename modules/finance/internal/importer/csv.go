package importer

import (
	"bytes"
	"encoding/csv"
	"errors"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/homecore/homecore/modules/finance/internal/ingest"
	"golang.org/x/text/encoding/charmap"
)

var decimalAmount = regexp.MustCompile(`^[+-]?([0-9]+([.,][0-9]+)?|[0-9]{1,3}(\.[0-9]{3})+,[0-9]+|[0-9]{1,3}(,[0-9]{3})+\.[0-9]+)$`)

func Cents(value string) (int64, error) {
	v := strings.TrimSpace(value)
	v = strings.NewReplacer("€", "", "$", "", " ", "", "\u00a0", "", "−", "-").Replace(v)
	if strings.HasPrefix(v, "(") && strings.HasSuffix(v, ")") {
		v = "-" + v[1:len(v)-1]
	}
	if len(v) > 32 || !decimalAmount.MatchString(v) {
		return 0, errors.New("invalid amount")
	}
	if strings.LastIndex(v, ",") > strings.LastIndex(v, ".") {
		v = strings.ReplaceAll(strings.ReplaceAll(v, ".", ""), ",", ".")
	} else {
		v = strings.ReplaceAll(v, ",", "")
	}
	q, ok := new(big.Rat).SetString(v)
	if !ok {
		return 0, errors.New("missing amount")
	}
	q.Mul(q, big.NewRat(100, 1))
	if !q.IsInt() || !q.Num().IsInt64() {
		return 0, errors.New("invalid cents")
	}
	return q.Num().Int64(), nil
}

type Columns map[string]string

var presets = map[string]Columns{
	"sparkasse":     {"date": "Buchungstag", "amount": "Betrag", "name": "Beguenstigter/Zahlungspflichtiger", "purpose": "Verwendungszweck"},
	"paypal":        {"amount": "Gross", "fee": "Fee", "reference": "Transaction ID"},
	"steam":         {"date": "Payment Date", "amount": "Payment Amount", "reference": "Payment ID"},
	"unity":         {"date": "Payout Date", "amount": "Payout Amount", "reference": "Payout ID"},
	"stripe":        {"date": "Created (UTC)", "amount": "Amount", "reference": "id"},
	"paddle":        {"date": "Transaction Date", "amount": "Gross", "reference": "Transaction ID"},
	"lemon_squeezy": {"date": "Created At", "amount": "Total", "reference": "Order Number"},
	"itch.io":       {"date": "Payout Date", "amount": "Amount"}, "csv": {},
}

func CSV(data []byte, preset string, mapping Columns) ([]ingest.Entry, error) {
	defaults, ok := presets[preset]
	if !ok {
		return nil, errors.New("unknown preset")
	}
	if !utf8.Valid(data) {
		data, _ = charmap.Windows1252.NewDecoder().Bytes(data)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	head, _, _ := bytes.Cut(data, []byte("\n"))
	reader := csv.NewReader(bytes.NewReader(data))
	for _, sep := range []rune{';', '\t'} {
		if bytes.Count(head, []byte(string(sep))) > bytes.Count(head, []byte(",")) {
			reader.Comma = sep
		}
	}
	rows, err := reader.ReadAll()
	if err != nil || len(rows) < 2 {
		return nil, errors.New("invalid CSV")
	}
	var out []ingest.Entry
	for _, row := range rows[1:] {
		get := func(key string, names ...string) string {
			if mapping[key] != "" {
				names = []string{mapping[key]}
			} else {
				names = append([]string{defaults[key], key}, names...)
			}
			for _, name := range names {
				for i, h := range rows[0] {
					if name != "" && strings.EqualFold(name, strings.TrimSpace(h)) && strings.TrimSpace(row[i]) != "" {
						return strings.TrimSpace(row[i])
					}
				}
			}
			return ""
		}
		var e ingest.Entry
		date := get("date", "Datum", "Booking Date", "Buchungstag", "Payout Date", "Payment Date", "Created At", "Created", "transaction_date", "payout_date", "created_at")
		layouts := []string{"2006-01-02", "02.01.2006", "02.01.06", "02/01/2006", "01/02/2006", "2006/01/02", "Jan 2, 2006"}
		if preset == "paypal" {
			layouts[3], layouts[4] = layouts[4], layouts[3]
		}
		for _, layout := range layouts {
			d := date
			if len(d) > 10 && d[4] == '-' {
				d = d[:10]
			}
			if parsed, err := time.Parse(layout, d); err == nil {
				e.Date = parsed.Format(time.DateOnly)
				break
			}
		}
		if e.Date == "" {
			return nil, errors.New("invalid date")
		}
		e.Amount, err = Cents(get("amount", "Betrag", "Brutto", "Gross", "Gross Amount", "Total", "Payout", "Net Amount", "Payout Amount", "Payment Amount", "payout_amount", "Earnings", "Net Revenue", "Net"))
		if err != nil {
			return nil, err
		}
		if fee := get("fee", "Gebühr", "Fees", "Transaction Fee", "Platform Fee"); fee != "" {
			v, err := Cents(fee)
			if err != nil {
				return nil, err
			}
			if v > 0 {
				v = -v
			}
			e.Fee = &v
		}
		e.Currency = strings.ToUpper(get("currency", "Währung", "Waehrung", "Currency Code", "Payout Currency"))
		e.Name = get("name", "Begünstigter/Zahlungspflichtiger", "Zahlungsempfänger*in", "Zahlungspflichtige*r", "Counterparty", "Customer", "Product Name")
		if e.Name == "" && preset != "csv" && preset != "sparkasse" {
			e.Name = preset
		}
		e.IBAN = get("iban", "Kontonummer/IBAN", "IBAN (Zahlungspflichtige*r/Zahlungsempfänger*in)")
		e.BIC = get("bic", "BIC (SWIFT-Code)")
		e.Purpose = get("purpose", "Description", "Verwendungszweck", "Subject", "Betreff", "Type", "Product")
		e.Reference = get("reference", "Transaktionscode", "Transaktions-ID", "End-to-End-Referenz", "Kundenreferenz (End-to-End)", "Transaction ID", "Payout ID", "transaction_id", "id")
		e.Status = "booked"
		switch strings.ToLower(get("status", "Info")) {
		case "pending", "vorgemerkt", "ausstehend":
			e.Status = "pending"
		}
		out = append(out, e)
	}
	return out, nil
}
