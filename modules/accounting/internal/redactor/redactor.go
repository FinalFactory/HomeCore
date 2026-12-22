package redactor

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/homecore/homecore/modules/accounting/internal/db"
	"github.com/homecore/homecore/modules/accounting/internal/ledger"
	"github.com/homecore/homecore/modules/accounting/internal/tax"
)

type Entity struct {
	Ref        string `json:"ref"`
	Kind       string `json:"kind"`
	Country    string `json:"country"`
	EU         bool   `json:"eu_member"`
	HasVAT     bool   `json:"has_vat_id"`
	VATCountry string `json:"vat_id_country"`
	MoR        bool   `json:"is_mor_platform"`
	Mode       string `json:"mor_mode"`
}
type Filter struct {
	Names    map[string]string
	Entities map[string]Entity
	dict     map[string]string
	re       *regexp.Regexp
}

func New(dictionary map[string]string) *Filter {
	f := &Filter{dict: map[string]string{}, Entities: map[string]Entity{}, Names: map[string]string{}}
	keys := []string{}
	for raw, token := range dictionary {
		v := strings.ToLower(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		f.dict[v] = token
		keys = append(keys, regexp.QuoteMeta(v))
	}
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) == len(keys[j]) {
			return keys[i] < keys[j]
		}
		return len(keys[i]) > len(keys[j])
	})
	if len(keys) > 0 {
		f.re = regexp.MustCompile("(?i)" + strings.Join(keys, "|"))
	}
	return f
}

var patterns = []struct {
	re    *regexp.Regexp
	token string
}{
	{regexp.MustCompile(`(?i)[\pL\d._%+\-]+@[\pL\d.\-]+\.[\pL]{2,}`), "EMAIL_REDACTED"},
	{regexp.MustCompile(`(?i)\b[A-Z]{2}\d{2}(?:[A-Z0-9]{11,30}|(?:[ -][A-Z0-9]{4}){2,7}[ -][A-Z0-9]{1,4})\b`), "IBAN_REDACTED"},
	{regexp.MustCompile(`(?i)\b([A-Z]{2})[ -]?([0-9][A-Z0-9]{5,12}|U\d{8}|[A-Z]\d{7,9}[A-Z]?)\b`), "VAT_ID_${1}_REDACTED"},
	{regexp.MustCompile(`\b[A-Z]{6}[A-Z0-9]{2}(?:[A-Z0-9]{3})?\b`), "BIC_REDACTED"},
	{regexp.MustCompile(`\b\d{2,3}[/ -]\d{3}[/ -]\d{4,5}\b`), "TAX_ID_REDACTED"},
	{regexp.MustCompile(`\+?\d(?:[ ()./\-]*\d){6,}`), "NUMBER_REDACTED"},
}

func (f *Filter) Scrub(s string) string {
	if f.re != nil {
		s = f.re.ReplaceAllStringFunc(s, func(raw string) string { return f.dict[strings.ToLower(raw)] })
	}
	for _, p := range patterns {
		s = p.re.ReplaceAllString(s, p.token)
	}
	return s
}

func tokens(d map[string]string, s, token string) {
	if s != "" {
		d[s] = token
	}
}

func Load(ctx context.Context, q db.Query) (*Filter, error) {
	var owner, business, addr, iban, email, vat, number, phone, city, postcode string
	e := q.QueryRow(ctx, "select owner_name,business_name,address,iban_business,email,ust_idnr,steuernummer,phone,city,postcode from acc.settings").Scan(&owner, &business, &addr, &iban, &email, &vat, &number, &phone, &city, &postcode)
	if e != nil {
		return nil, e
	}
	d := map[string]string{owner: "OWNER_REDACTED", business: "BUSINESS_REDACTED", addr: "ADDRESS_REDACTED", iban: "BUSINESS_IBAN_01", email: "EMAIL_REDACTED", vat: "VAT_ID_DE_REDACTED", number: "TAX_ID_REDACTED", phone: "PHONE_REDACTED", city: "CITY_REDACTED", postcode: "POSTCODE_REDACTED"}
	rows, e := q.Query(ctx, "select id,pseudonym_code,kind,country,vat_id,name,email,iban,address_json,mor_mode from acc.entities order by pseudonym_code")
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	entities := map[string]Entity{}
	names := map[string]string{}
	for rows.Next() {
		var id, name, email, iban, vat string
		var a map[string]string
		var v Entity
		if e = rows.Scan(&id, &v.Ref, &v.Kind, &v.Country, &vat, &name, &email, &iban, &a, &v.Mode); e != nil {
			return nil, e
		}
		v.EU = tax.EU(v.Country)
		v.HasVAT = vat != ""
		v.MoR = v.Kind == "mor_platform"
		if len(vat) >= 2 && regexp.MustCompile("^[A-Z]{2}").MatchString(vat) {
			v.VATCountry = vat[:2]
		}
		entities[id] = v
		names[v.Ref] = name
		tokens(d, name, v.Ref)
		tokens(d, email, "EMAIL_REDACTED")
		tokens(d, iban, "PRIVATE_IBAN_01")
		tokens(d, vat, "VAT_ID_"+v.VATCountry+"_REDACTED")
		for _, s := range a {
			tokens(d, s, "ADDRESS_REDACTED")
		}
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	f := New(d)
	f.Entities = entities
	f.Names = names
	return f, nil
}

// Unknown free text is withheld even after scrubbing. Only recognized references and tax terms cross the boundary.
var allowed = regexp.MustCompile(`\b(?:(?:VENDOR|PERSON|CUSTOMER)_\d+|[A-Z_]+_REDACTED|(?:PRIVATE|BUSINESS)_IBAN_\d+|SaaS|Software|Hardware|Lizenz|Provision|Hosting|Abo)\b`)

func (f *Filter) Text(s string) string {
	return strings.Join(allowed.FindAllString(f.Scrub(s), -1), " ")
}

func (f *Filter) Booking(b ledger.Booking) map[string]any {
	var snapshot struct{ Purpose string }
	_ = json.Unmarshal(b.Snapshot, &snapshot)
	return map[string]any{"booking_id": b.ID, "entity": f.Entities[b.Entity], "description": f.Text(b.Description), "purpose": f.Text(snapshot.Purpose), "payment_date": b.Payment, "euer_tax_year": b.Year, "direction": b.Direction, "entry_type": b.Entry, "tax_regime_snapshot": b.Regime, "amounts": b.Amounts, "has_receipt": b.Doc != "", "is_ten_day_rule": b.Ten}
}
