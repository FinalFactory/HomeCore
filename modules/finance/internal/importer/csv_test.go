package importer

import "testing"

func TestCSVPresets(t *testing.T) {
	for preset, columns := range map[string]string{
		"sparkasse": "Buchungstag;Betrag", "paypal": "Date;Gross", "steam": "Payment Date;Payment Amount",
		"unity": "Payout Date;Payout Amount", "stripe": "Created (UTC);Amount", "paddle": "Transaction Date;Gross",
		"lemon_squeezy": "Created At;Total", "itch.io": "Payout Date;Amount", "csv": "Date;Amount",
	} {
		t.Run(preset, func(t *testing.T) {
			entries, err := CSV([]byte(columns+";Currency;Fee\n2026-02-01;1.234,56;EUR;0,01"), preset, nil)
			if err != nil || len(entries) != 1 || entries[0].Amount != 123456 || *entries[0].Fee != -1 {
				t.Fatal(err, entries)
			}
		})
	}
}
func TestRejectImpreciseAmounts(t *testing.T) {
	for _, s := range []string{"1.009", "1e10", "0.1/2", "NaN", "18446744073709551615", "1.2.3,45", "0xFF"} {
		if _, err := Cents(s); err == nil {
			t.Error("accepted", s)
		}
	}
}
