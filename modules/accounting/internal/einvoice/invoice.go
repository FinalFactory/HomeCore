package einvoice

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/homecore/homecore/modules/accounting/internal/tax"
	"github.com/shopspring/decimal"
	en "github.com/speedata/einvoice"
	pdf "github.com/speedata/pdfdisassembler"
)

type Party struct{ Name, Street, Postcode, City, Country, Email, Phone, Contact, VAT, Tax, IBAN, Kind string }
type Line struct {
	Name string `json:"name"`
	Net  int64  `json:"net_cents"`
	Rate int64  `json:"rate"`
}
type Invoice struct {
	Seller, Buyer               Party
	Number, Regime, Ref, Cancel string
	Issue, Service, Due         time.Time
	Lines                       []Line
}

func (p Party) party() en.Party {
	a := en.Party{Name: p.Name, VATaxRegistration: p.VAT, FCTaxRegistration: p.Tax, PostalAddress: &en.PostalAddress{Line1: p.Street, PostcodeCode: p.Postcode, City: p.City, CountryID: p.Country}, URIUniversalCommunication: p.Email, URIUniversalCommunicationScheme: "EM"}
	if p.Contact != "" {
		a.DefinedTradeContact = []en.DefinedTradeContact{{PersonName: p.Contact, EMail: p.Email, PhoneNumber: p.Phone}}
	}
	return a
}

const (
	Small   = "Gemäß § 19 UStG wird keine Umsatzsteuer berechnet."
	Reverse = "Steuerschuldnerschaft des Leistungsempfängers (Reverse Charge) gemäß § 13b UStG / Art. 196 MwStSystRL."
	Abroad  = "Nicht steuerbare sonstige Leistung im Drittland (Reverse Charge)."
)

var vat = regexp.MustCompile("^[A-Z]{2}[A-Z0-9]{2,12}$")

func (i Invoice) model() (*en.Invoice, error) {
	if len(i.Lines) == 0 || len(i.Lines) > 200 || i.Seller.IBAN == "" || i.Seller.Contact == "" || i.Seller.Phone == "" || i.Seller.Email == "" || i.Buyer.Email == "" {
		return nil, errors.New("missing invoice lines, IBAN or contact")
	}
	if i.Ref == "" {
		i.Ref = "N/A"
	}
	a := &en.Invoice{InvoiceNumber: i.Number, InvoiceDate: i.Issue, OccurrenceDateTime: i.Service, BuyerReference: i.Ref, InvoiceCurrencyCode: "EUR", TaxTotalCurrency: "EUR",
		InvoiceTypeCode: en.DocumentCommercialInvoice, Seller: i.Seller.party(), Buyer: i.Buyer.party(), BPSpecifiedDocumentContextParameter: en.BPPEPPOLBilling01,
		PaymentMeans:               []en.PaymentMeans{{TypeCode: 58, PayeePartyCreditorFinancialAccountIBAN: i.Seller.IBAN}},
		SpecifiedTradePaymentTerms: []en.SpecifiedTradePaymentTerms{{DueDate: i.Due, Description: "Zahlbar bis " + i.Due.Format("02.01.2006")}}}
	a.Seller.ID = []string{i.Seller.Email}
	if i.Cancel != "" {
		a.InvoiceTypeCode = en.DocumentCreditNote
		a.InvoiceReferencedDocument = []en.ReferencedDocument{{ID: i.Cancel}}
		a.Notes = append(a.Notes, en.Note{Text: "Stornorechnung zu " + i.Cancel})
	}
	category, note := "S", ""
	switch {
	case i.Buyer.Country != "DE" && i.Buyer.Kind != "b2c_private":
		if tax.EU(i.Buyer.Country) {
			if !vat.MatchString(i.Seller.VAT) || !vat.MatchString(i.Buyer.VAT) || !strings.HasPrefix(i.Seller.VAT, "DE") || !(strings.HasPrefix(i.Buyer.VAT, i.Buyer.Country) || i.Buyer.Country == "GR" && strings.HasPrefix(i.Buyer.VAT, "EL")) {
				return nil, errors.New("both EU VAT IDs required")
			}
			category, note = "AE", Reverse
		} else {
			category, note = "O", Abroad
			a.Seller.VATaxRegistration = ""
			a.Buyer.VATaxRegistration = ""
		}
	case i.Regime == tax.KU:
		category, note = "E", Small
	}
	if note != "" {
		a.Notes = append(a.Notes, en.Note{Text: note})
	}
	for n, l := range i.Lines {
		if l.Net <= 0 || l.Net > tax.MaxCents || l.Name == "" || len(l.Name) > 350 || l.Rate != 0 && l.Rate != 7 && l.Rate != 19 {
			return nil, errors.New("invalid invoice line")
		}
		code := category
		if code != "S" {
			l.Rate = 0
		} else if l.Rate == 0 {
			code = "Z"
		}
		net := decimal.New(l.Net, -2)
		a.InvoiceLines = append(a.InvoiceLines, en.InvoiceLine{LineID: strconv.Itoa(n + 1), ItemName: l.Name, BilledQuantity: decimal.NewFromInt(1), BilledQuantityUnit: "H87", NetPrice: net, Total: net, TaxTypeCode: "VAT", TaxCategoryCode: code, TaxRateApplicablePercent: decimal.NewFromInt(l.Rate)})
	}
	a.GuidelineSpecifiedDocumentContextParameter = en.SpecEN16931
	a.UpdateApplicableTradeTax(map[string]string{category: note})
	a.UpdateTotals()
	return a, nil
}

func Generate(i Invoice) ([]byte, []byte, *en.Invoice, error) {
	a, e := i.model()
	if e != nil {
		return nil, nil, nil, e
	}
	write := func(schema en.CodeSchemaType, spec en.SpecificationID) ([]byte, error) {
		a.SchemaType = schema
		a.GuidelineSpecifiedDocumentContextParameter = spec
		var b bytes.Buffer
		if e := a.Write(&b); e != nil {
			return nil, e
		}
		check, e := Parse(b.Bytes())
		if e != nil {
			return nil, e
		}
		if !check.CanValidate() {
			return nil, errors.New("unsupported profile")
		}
		if e = check.Validate(); e != nil {
			return nil, fmt.Errorf("%s: %w", schema, e)
		}
		return b.Bytes(), nil
	}
	xml, e := write(en.UBL, en.SpecXRechnung30)
	if e != nil {
		return nil, nil, nil, e
	}
	cii, e := write(en.CII, en.SpecEN16931)
	if e != nil {
		return nil, nil, nil, e
	}
	doc, e := render(i, a, cii)
	return xml, doc, a, e
}

func Parse(data []byte) (inv *en.Invoice, err error) {
	defer func() {
		if recover() != nil {
			inv = nil
			err = errors.New("malformed invoice")
		}
	}()
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		r, e := pdf.Open(bytes.NewReader(data))
		if e != nil {
			return nil, e
		}
		defer r.Close()
		data = nil
		for _, f := range r.EmbeddedFiles() {
			switch strings.ToLower(f.Name) {
			case "factur-x.xml", "zugferd-invoice.xml", "xrechnung.xml":
				if ef, ok := f.Spec.Dict("EF"); ok {
					for _, k := range []string{"F", "UF"} {
						if s, ok := ef.Stream(k); ok {
							data, e = s.Content()
							if e != nil {
								return nil, e
							}
							break
						}
					}
				}
			}
			if data != nil {
				break
			}
		}
	}
	if len(data) == 0 || len(data) > 8<<20 || bytes.Contains(data, []byte("<!DOCTYPE")) {
		return nil, errors.New("no supported invoice XML")
	}
	return en.ParseReader(bytes.NewReader(data))
}
