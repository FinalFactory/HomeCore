package auth

import (
	"strings"
	"testing"
)

func TestNormalizePairingCode(t *testing.T) {
	valid := map[string]string{
		"ABCD-EFGH":       "ABCDEFGH",
		"abcd-efgh":       "ABCDEFGH",
		"ABCDEFGH":        "ABCDEFGH",
		" abcd efgh\n":    "ABCDEFGH",
		"a-b-c-d-e-f-g-h": "ABCDEFGH",
		"2345-6789":       "23456789",
		"\tWXYZ--2345 ":   "WXYZ2345",
	}
	for raw, want := range valid {
		if got, ok := NormalizePairingCode(raw); !ok || got != want {
			t.Errorf("NormalizePairingCode(%q) = %q, %v; want %q", raw, got, ok, want)
		}
	}
	invalid := []string{
		"",
		"----",
		"ABCD-EFG",           // too short
		"ABCD-EFGHJ",         // too long
		"ABCD-EFG0",          // zero is not in the alphabet
		"ABCD-EFGO",          // neither is the letter O
		"ABCD-EFG1",          // nor one
		"ABCD-EFGI",          // nor the letter I
		"ABCD_EFGH",          // only dashes and spaces separate
		"ABCD-EFGÄ",          // non-ASCII letter
		"ＡＢＣＤ-ＥＦＧＨ",          // full-width look-alikes
		"ABCD-EFGH' OR '1'=", // junk after a valid prefix
		strings.Repeat("A", 4096),
	}
	for _, raw := range invalid {
		if got, ok := NormalizePairingCode(raw); ok {
			t.Errorf("NormalizePairingCode(%q) accepted as %q", raw, got)
		}
	}
}

func TestFormatPairingCode(t *testing.T) {
	if got := FormatPairingCode("ABCDEFGH"); got != "ABCD-EFGH" {
		t.Errorf("got %q", got)
	}
	if got := FormatPairingCode("ABC"); got != "ABC" {
		t.Errorf("malformed code changed to %q", got)
	}
}

func TestGeneratePairingCode(t *testing.T) {
	if len(pairingAlphabet) != 32 {
		// One random byte maps to one symbol without bias only for a power of two.
		t.Fatalf("alphabet has %d symbols", len(pairingAlphabet))
	}
	if strings.ContainsAny(pairingAlphabet, "0O1Il") {
		t.Fatal("alphabet contains ambiguous symbols")
	}
	seen := map[string]bool{}
	symbols := map[rune]bool{}
	for range 500 {
		code, err := generatePairingCode()
		if err != nil {
			t.Fatal(err)
		}
		if len(code) != pairingCodeLength {
			t.Fatalf("code %q has the wrong length", code)
		}
		for _, r := range code {
			if !strings.ContainsRune(pairingAlphabet, r) {
				t.Fatalf("code %q has a symbol outside the alphabet", code)
			}
			symbols[r] = true
		}
		if normalized, ok := NormalizePairingCode(FormatPairingCode(code)); !ok || normalized != code {
			t.Fatalf("code %q does not survive formatting", code)
		}
		if seen[code] {
			t.Fatalf("code %q issued twice", code)
		}
		seen[code] = true
	}
	// 4000 draws from 32 symbols miss any given one with probability (31/32)^4000.
	if len(symbols) != len(pairingAlphabet) {
		t.Errorf("only %d of %d symbols ever used", len(symbols), len(pairingAlphabet))
	}
}

func TestCleanDeviceName(t *testing.T) {
	for raw, want := range map[string]string{
		"Pixel 9":                   "Pixel 9",
		"  Pixel\t9 \n":             "Pixel 9",
		"Pixel\x00\x1b[31m 9":       "Pixel [31m 9",
		"":                          "",
		" \n\t":                     "",
		strings.Repeat("ä", 200):    strings.Repeat("ä", maxDeviceNameRunes),
		"bad\xffbyte":               "bad byte",
		"<script>alert(1)</script>": "<script>alert(1)</script>", // stored as text; the UI escapes it
	} {
		if got := cleanDeviceName(raw); got != want {
			t.Errorf("cleanDeviceName(%q) = %q, want %q", raw, got, want)
		}
	}
}
