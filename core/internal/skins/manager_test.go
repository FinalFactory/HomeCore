package skins

import (
	"os"
	"strings"
	"testing"
)

func TestBundled(t *testing.T) {
	for _, name := range []string{"forest-dusk", "classic-split"} {
		raw, err := os.ReadFile("../../../skins/" + name + "/skin.yaml")
		if err != nil {
			t.Fatal(err)
		}
		s, err := parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if s.ID != "core."+name || !supports(s, "dark") || supports(s, "light") != (name == "forest-dusk") || supports(s, "auto") {
			t.Fatal("unexpected scheme support")
		}
	}
}

func TestRejectInvalid(t *testing.T) {
	raw, err := os.ReadFile("../../../skins/forest-dusk/skin.yaml")
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, from, to string }{
		{"contrast", "#ffffff", "#162125"},
		{"css", "#55d39a", "url(javascript:bad)"},
		{"unknown", "layout:", "css: body{}\nlayout:"},
		{"action", "solid", "outline;display:none"},
		{"scheme", "default_scheme: dark", "default_scheme: custom"},
		{"extra document", "", "---\ncss: bad"},
	} {
		t.Run(test.name, func(t *testing.T) {
			value := strings.Replace(string(raw), test.from, test.to, 1)
			if test.from == "" {
				value = string(raw) + "\n" + test.to
			}
			if _, err := parse([]byte(value)); err == nil {
				t.Fatal("accepted invalid skin")
			}
		})
	}
}
