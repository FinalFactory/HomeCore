package einvoice

import (
	"bytes"
	"fmt"
	"time"

	"github.com/boxesandglue/boxesandglue/backend/bag"
	"github.com/boxesandglue/boxesandglue/backend/document"
	"github.com/boxesandglue/boxesandglue/frontend"
	en "github.com/speedata/einvoice"
	"golang.org/x/image/font/gofont/goregular"
)

func render(i Invoice, a *en.Invoice, xml []byte) ([]byte, error) {
	var buf bytes.Buffer
	f, e := frontend.NewForWriter(&buf)
	if e != nil {
		return nil, e
	}
	d := f.Doc
	d.Format = document.FormatPDFA3b
	d.Title = "Rechnung " + i.Number
	d.Author = i.Seller.Name
	if i.Cancel != "" {
		d.Title = "Stornorechnung " + i.Number
	}
	if _, e = d.LoadSRGBColorprofile(); e != nil {
		return nil, e
	}
	d.AttachFile(document.Attachment{Name: "factur-x.xml", MimeType: "text/xml", Description: "Factur-X", Data: xml, ModDate: time.Now(), AFRelationship: "Alternative"})
	x := document.XMPExtension{Schema: "Factur-X PDFA Extension Schema", NamespaceURI: "urn:factur-x:pdfa:CrossIndustryDocument:invoice:1p0#", Prefix: "fx",
		Values: map[string]string{"DocumentType": "INVOICE", "DocumentFileName": "factur-x.xml", "Version": "1.0", "ConformanceLevel": "EN 16931"}}
	for _, key := range []string{"DocumentType", "DocumentFileName", "Version", "ConformanceLevel"} {
		x.Properties = append(x.Properties, document.XMPExtensionProperty{Name: key, ValueType: "Text", Category: "external", Description: key})
	}
	d.AddXMPExtension(x)
	ff := f.NewFontFamily("Go")
	if e = ff.AddMember(&frontend.FontSource{Data: goregular.TTF}, frontend.FontWeight400, frontend.FontStyleNormal); e != nil {
		return nil, e
	}
	page := d.NewPage()
	y := bag.MustSP("275mm")
	line := func(size, s string) {
		if e != nil || s == "" {
			return
		}
		t := frontend.NewText()
		t.Settings[frontend.SettingFontFamily] = ff
		t.Settings[frontend.SettingSize] = bag.MustSP(size)
		t.Items = append(t.Items, s)
		vl, _, err := f.FormatParagraph(t, bag.MustSP("170mm"))
		if err != nil {
			e = err
			return
		}
		h := vl.Height + vl.Depth + bag.MustSP("4mm")
		if y-h < bag.MustSP("17mm") {
			page.Shipout()
			page = d.NewPage()
			y = bag.MustSP("275mm")
		}
		page.OutputAt(bag.MustSP("20mm"), y, vl)
		y -= h
	}
	party := func(p Party) {
		line("13pt", p.Name)
		line("10pt", p.Street+" · "+p.Postcode+" "+p.City+" · "+p.Country+"   "+p.VAT)
	}
	party(i.Seller)
	line("10pt", i.Seller.Contact+"   "+i.Seller.Email+"   "+i.Seller.Phone+"   "+i.Seller.Tax)
	y -= bag.MustSP("9mm")
	party(i.Buyer)
	y -= bag.MustSP("10mm")
	line("22pt", d.Title)
	line("11pt", fmt.Sprintf("Datum %s     Leistung %s     Referenz %s", i.Issue.Format("02.01.2006"), i.Service.Format("02.01.2006"), i.Ref))
	for _, l := range a.InvoiceLines {
		line("11pt", fmt.Sprintf("%s    %s    ·    1 × %s EUR netto    ·    %s %%", l.LineID, l.ItemName, l.Total.StringFixed(2), l.TaxRateApplicablePercent))
	}
	y -= bag.MustSP("5mm")
	line("12pt", "Netto    "+a.TaxBasisTotal.StringFixed(2)+" EUR")
	for _, t := range a.TradeTaxes {
		line("11pt", "USt "+t.Percent.String()+" % auf "+t.BasisAmount.StringFixed(2)+" EUR    "+t.CalculatedAmount.StringFixed(2)+" EUR")
	}
	line("17pt", "Gesamt    "+a.GrandTotal.StringFixed(2)+" EUR")
	for _, n := range a.Notes {
		line("10pt", n.Text)
	}
	line("11pt", "Zahlbar bis "+i.Due.Format("02.01.2006")+"   ·   IBAN "+i.Seller.IBAN)
	if e != nil {
		return nil, e
	}
	page.Shipout()
	e = f.Finish()
	return buf.Bytes(), e
}
