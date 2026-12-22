package einvoice

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/homecore/homecore/modules/accounting/internal/tax"
	pdf "github.com/speedata/pdfdisassembler"
)

func TestRoundtrip(t *testing.T) {
	for _, c := range []struct {
		country, regime, cancel string
		gross                   int64
	}{{"DE", tax.Regular, "", 11900}, {"DE", tax.KU, "", 10000}, {"IE", tax.Regular, "", 10000}, {"US", tax.Regular, "", 10000}, {"DE", tax.Regular, "RE-2026-0001", 11900}} {
		t.Run(c.country+c.regime+c.cancel, func(t *testing.T) {
			d := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			i := Invoice{Number: "RE-2026-0002", Regime: c.regime, Cancel: c.cancel, Issue: d, Due: d.AddDate(0, 0, 14), Service: d,
				Seller: Party{Name: "Muster & Co.", Country: "DE", City: "Berlin", Street: "Hauptstraße 1", Postcode: "10115", VAT: "DE123456789", Tax: "123/456/78901", Email: "a@example.org", Contact: "Jörg Müller", Phone: "+49 30 12345678", IBAN: "DE89370400440532013000"},
				Buyer:  Party{Name: "Kunde", Country: c.country, City: "Berlin", Street: "Markt 2", Postcode: "10115", Email: "b@example.org", VAT: c.country + "123456789"}, Lines: []Line{{"Entwicklung", 10000, 19}}}
			x, p, _, e := Generate(i)
			if e != nil {
				t.Fatal(e)
			}
			if dir := os.Getenv("ACCOUNTING_VALIDATOR_DIR"); dir != "" {
				pr, e := pdf.Open(bytes.NewReader(p))
				if e != nil {
					t.Fatal(e)
				}
				defer pr.Close()
				ef, _ := pr.EmbeddedFiles()[0].Spec.Dict("EF")
				stream, _ := ef.Stream("F")
				cii, e := stream.Content()
				if e != nil {
					t.Fatal(e)
				}
				for ext, data := range map[string][]byte{".xml": x, ".pdf": p, "-CII.xml": cii} {
					if e = os.WriteFile(filepath.Join(dir, c.country+c.regime+c.cancel+ext), data, 0600); e != nil {
						t.Fatal(e)
					}
				}
			}
			if !bytes.Contains(p, []byte("pdfaid")) || !bytes.Contains(p, []byte("factur-x.xml")) {
				t.Fatal("missing XMP")
			}
			var prev []any
			for _, data := range [][]byte{x, p} {
				a, e := Parse(data)
				if e != nil {
					t.Fatal(e)
				}
				if e = a.Validate(); e != nil {
					t.Fatal(e)
				}
				if a.InvoiceNumber != i.Number || a.GrandTotal.Shift(2).IntPart() != c.gross || a.Seller.Name != i.Seller.Name || a.InvoiceLines[0].ItemName != "Entwicklung" {
					t.Fatal(a)
				}
				fields := []any{a.InvoiceNumber, a.InvoiceDate, a.OccurrenceDateTime, a.Seller.Name, a.Seller.VATaxRegistration, a.GrandTotal.String(), a.TaxTotal.String(), a.InvoiceLines[0].TaxCategoryCode}
				if prev != nil && !reflect.DeepEqual(prev, fields) {
					t.Fatal(prev, fields)
				}
				prev = fields
			}
		})
	}
}
