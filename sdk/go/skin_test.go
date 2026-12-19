package sdk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseValidSkinAndRejectLowContrast(t *testing.T) {
	valid := []byte(`
id: core.forest-dusk
name: Forest Dusk
version: 1.0.0
schema_version: 1
default_scheme: dark
layout:
  nav_position: top-bar
  mobile_nav: bottom-bar
  shell_width: contained
  density: balanced
  master_detail: list-left
  rail_width: standard
  sheet_presentation: centered-modal
  hero_style: illustrated-banner
shape:
  radius_profile: rounded
  card_surface: bordered-flat
  font_family: system-sans
actions:
  primary:
    emphasis: solid
    weight: semibold
  danger_mild:
    emphasis: outline
    weight: medium
  danger_destructive:
    emphasis: solid
    weight: bold
schemes:
  dark:
    surfaces:
      base: "#0c1316"
      bar: "#101a1e"
      panel: "#162125"
      raised: "#1b292e"
      hover: "#213338"
      selected: "#20372f"
    borders:
      default: "#384b50"
      strong: "#637d7d"
    text:
      strong: "#ffffff"
      default: "#eef3f1"
      muted: "#a5b7b1"
    roles:
      accent: "#55d39a"
      positive: "#55d39a"
      warning: "#f5c469"
      danger: "#ff8c8c"
      info: "#7ec8ff"
      ai: "#c7a6ff"
`)
	skin, err := ParseSkin(valid)
	if err != nil {
		t.Fatalf("expected valid skin to pass: %v", err)
	}
	if skin.Layout.MasterDetail != "list-left" {
		t.Fatalf("unexpected layout.master_detail: %s", skin.Layout.MasterDetail)
	}

	// Reject a skin that violates WCAG AA readability (< 4.5:1)
	unreadable := []byte(`
id: bad.invisible
name: Low Contrast
version: 1.0.0
schema_version: 1
layout:
  nav_position: left-sidebar
  mobile_nav: bottom-bar
  shell_width: full-bleed
  density: compact
  master_detail: top-bottom
  rail_width: narrow
  sheet_presentation: right-drawer
  hero_style: hidden
shape:
  radius_profile: sharp
  card_surface: bordered-flat
  font_family: system-sans
schemes:
  dark:
    surfaces:
      base: "#101418"
      bar: "#14191e"
      panel: "#181e24"
      raised: "#1e262e"
      hover: "#242e38"
      selected: "#22303c"
    borders:
      default: "#303a45"
      strong: "#506070"
    text:
      strong: "#ffffff"
      default: "#e5e9f0"
      muted: "#2b333b"
    roles:
      accent: "#55d39a"
      positive: "#55d39a"
      warning: "#f5c469"
      danger: "#ff8c8c"
      info: "#7ec8ff"
      ai: "#c7a6ff"
`)
	if _, err := ParseSkin(unreadable); err == nil {
		t.Fatal("expected skin with unreadable muted text to be rejected by WCAG contrast guard")
	}
}

func TestBundledSkinsValid(t *testing.T) {
	for _, rel := range []string{
		filepath.Join("..", "..", "skins", "forest-dusk", "skin.yaml"),
		filepath.Join("..", "..", "skins", "classic-split", "skin.yaml"),
	} {
		data, err := os.ReadFile(rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		if _, err := ParseSkin(data); err != nil {
			t.Fatalf("skin %s failed validation: %v", rel, err)
		}
	}
}
