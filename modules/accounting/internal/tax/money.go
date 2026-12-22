package tax

import (
	"fmt"
	"strings"
	"time"
)

const (
	KU       = "kleinunternehmer"
	Regular  = "regelbesteuerung"
	Prior    = 2_500_000
	Current  = 10_000_000
	OSS      = 1_000_000
	GWG      = 80_000
	MaxCents = 1_000_000_000_000
)

// Round divides a signed amount by a positive denominator, rounding ties away from zero.
func Round(n, d int64) int64 {
	q, r := n/d, n%d
	if r >= d-d/2 {
		return q + 1
	}
	if r <= -(d - d/2) {
		return q - 1
	}
	return q
}

func Euros(n int64) string {
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	return fmt.Sprintf("%s%d,%02d", sign, n/100, n%100)
}

func EU(country string) bool {
	return len(country) == 2 && strings.Contains(" AT BE BG HR CY CZ DE DK EE ES FI FR GR HU IE IT LT LU LV MT NL PL PT RO SE SI SK ", " "+country+" ")
}

func Year(p, s time.Time, recurring bool) (int, bool) {
	y := p.Year()
	if recurring && ((p.Month() == 12 && p.Day() >= 22 && s.Year() == y+1) || (p.Month() == 1 && p.Day() <= 10 && s.Year() == y-1)) {
		return s.Year(), true
	}
	return y, false
}

func Regime(selected string, founding bool, prior, current int64) string {
	if prior > Prior || current > Current || founding && current > Prior {
		return Regular
	}
	return selected
}

type Amounts struct {
	Net   int64  `json:"net_cents"`
	VAT   int64  `json:"vat_cents"`
	Gross int64  `json:"gross_cents"`
	RC    int64  `json:"reverse_charge_vat_cents"`
	Input int64  `json:"vorsteuer_cents"`
	Rule  string `json:"tax_rule"`
}

func Calculate(net, rate int64, regime, direction, kind, country, category string) Amounts {
	a := Amounts{Net: net, Gross: net, Rule: "non_taxable_private"}
	foreign := country != "" && country != "DE"
	business := kind == "b2b_company" || kind == "mor_platform"
	switch direction {
	case "income":
		switch {
		case foreign && business:
			a.Rule = "ust_0_export"
			if EU(country) {
				a.Rule = "eu_b2b_rc_out"
			}
		case foreign && EU(country) && kind == "b2c_private":
			a.Rule = "oss_eu_b2c"
			if regime == Regular {
				a.VAT = Round(net*rate, 100)
			}
		case regime == KU:
			a.Rule = "ku_19"
		default:
			a.Rule = fmt.Sprintf("ust_%d", rate)
			a.VAT = Round(net*rate, 100)
		}
	case "expense":
		if foreign && business && (category == "service" || category == "fee") {
			a.Rule = "rc_13b_noneu_in"
			if EU(country) {
				a.Rule = "rc_13b_eu_in"
			}
			a.RC = Round(net*19, 100)
			if regime == Regular {
				a.Input = a.RC
			}
		} else {
			a.Rule = fmt.Sprintf("ust_%d", rate)
			a.VAT = Round(net*rate, 100)
			if regime == Regular {
				a.Input = a.VAT
			}
		}
	}
	a.Gross += a.VAT
	return a
}

type Asset struct {
	Name     string `json:"name"`
	ID       string `json:"purchase_booking_id"`
	Date     string `json:"acquisition_date"`
	Method   string `json:"method"`
	Months   int64  `json:"useful_life_months"`
	Cost     int64  `json:"depreciable_cents"`
	Disposal string `json:"disposal_date"`
}

func Depreciation(a Asset, year int) int64 {
	d, _ := time.Parse(time.DateOnly, a.Date)
	if year < d.Year() {
		return 0
	}
	if a.Method != "linear_afa" {
		if year == d.Year() {
			return a.Cost
		}
		return 0
	}
	// Difference of cumulative totals ensures the final month clears the exact cost.
	cumulative := func(y int) int64 {
		months := int64((y-d.Year())*12 + 13 - int(d.Month()))
		if end, e := time.Parse(time.DateOnly, a.Disposal); e == nil {
			months = min(months, int64((end.Year()-d.Year())*12+int(end.Month()-d.Month())+1))
		}
		return Round(a.Cost*max(0, min(a.Months, months)), a.Months)
	}
	return cumulative(year) - cumulative(year-1)
}
