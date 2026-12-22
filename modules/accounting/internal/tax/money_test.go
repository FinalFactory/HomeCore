package tax

import (
	"testing"
	"time"
)

func TestSignedRounding(t *testing.T) {
	for n, want := range map[int64]int64{49: 0, 50: 1, 51: 1, -49: 0, -50: -1, -51: -1, 1999 * 19: 380} {
		if Round(n, 100) != want {
			t.Fatal(n)
		}
	}
}

func TestThresholds(t *testing.T) {
	for _, c := range []struct {
		prior, now        int64
		founding, regular bool
	}{{Prior, Current, false, false}, {Prior + 1, 0, false, true}, {0, Current + 1, false, true}, {0, Prior, true, false}, {0, Prior + 1, true, true}} {
		if (Regime(KU, c.founding, c.prior, c.now) == Regular) != c.regular {
			t.Fatal(c)
		}
	}
}

func TestTenDays(t *testing.T) {
	for _, c := range []struct {
		paid, service string
		year          int
		apply         bool
	}{{"2025-12-21", "2026-01-02", 2025, false}, {"2025-12-22", "2026-01-02", 2026, true}, {"2026-01-10", "2025-12-31", 2025, true}, {"2026-01-11", "2025-12-31", 2026, false}} {
		p, _ := time.Parse(time.DateOnly, c.paid)
		s, _ := time.Parse(time.DateOnly, c.service)
		y, apply := Year(p, s, true)
		if y != c.year || apply != c.apply {
			t.Fatal(c)
		}
		if _, ok := Year(p, s, false); ok {
			t.Fatal("not recurring")
		}
	}
}

func TestReverseCharge(t *testing.T) {
	for country, rule := range map[string]string{"IE": "rc_13b_eu_in", "US": "rc_13b_noneu_in"} {
		for _, r := range []string{Regular, KU} {
			t.Run(country+r, func(t *testing.T) {
				a := Calculate(1999, 0, r, "expense", "b2b_company", country, "service")
				if a.RC != 380 || a.Gross != 1999 || a.Rule != rule || r == KU && a.Input != 0 || r == Regular && a.Input != 380 {
					t.Fatal(a)
				}
			})
		}
	}
}

func TestAfA(t *testing.T) {
	a := Asset{Date: "2025-12-01", Months: 36, Cost: 100001, Method: "linear_afa"}
	var sum int64
	for y := 2025; y < 2031; y++ {
		sum += Depreciation(a, y)
	}
	if sum != a.Cost || Depreciation(a, 2025) != 2778 {
		t.Fatal(sum)
	}
	a.Method = "digital_1y"
	if Depreciation(a, 2025) != a.Cost || Depreciation(a, 2026) != 0 {
		t.Fatal(a)
	}
}
