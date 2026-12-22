package redactor

import (
	"strings"
	"testing"
)

func FuzzScrub(f *testing.F) {
	f.Add("Jörg Müller")
	f.Add("Muster GmbH")
	f.Add("Мария Морозова")
	f.Fuzz(func(t *testing.T, name string) {
		if len(name) < 4 || len(name) > 100 || strings.ContainsAny(name, "\x00\n") {
			return
		}
		r := New(map[string]string{name: "VENDOR_0019"})
		s := r.Text(name + " DE89370400440532013000 iban@test.de 12/345/67890 +49 170 99887766 IE1234567A COBADEFFXXX")
		for _, raw := range []string{"DE8937", "@test", "345/", "99887766", "1234567A", "COBADEFF"} {
			if strings.Contains(s, raw) {
				t.Fatal(s)
			}
		}
	})
}

func TestResidual(t *testing.T) {
	s := New(nil).Scrub("IE1234567A COBADEFFXXX 12/345/67890 Max@test.de +49 30 12345678")
	for _, token := range []string{"VAT_ID_IE_REDACTED", "BIC_REDACTED", "TAX_ID_REDACTED", "EMAIL_REDACTED", "NUMBER_REDACTED"} {
		if !strings.Contains(s, token) {
			t.Fatal(s)
		}
	}
}
