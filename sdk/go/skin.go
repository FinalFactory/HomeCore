package sdk

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"

	"gopkg.in/yaml.v3"
)

var hexColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// SkinManifest defines a purely declarative, future-proof HomeCore Skin.
// Skins NEVER target module-specific elements and NEVER execute code or raw CSS.
type SkinManifest struct {
	ID            string               `yaml:"id" json:"id"`
	Name          string               `yaml:"name" json:"name"`
	Version       string               `yaml:"version" json:"version"`
	SchemaVersion int                  `yaml:"schema_version" json:"schema_version"`
	Author        string               `yaml:"author,omitempty" json:"author,omitempty"`
	Description   string               `yaml:"description,omitempty" json:"description,omitempty"`
	DefaultScheme string               `yaml:"default_scheme,omitempty" json:"default_scheme,omitempty"`
	Layout        SkinLayoutRules      `yaml:"layout" json:"layout"`
	Shape         SkinShapeRules       `yaml:"shape" json:"shape"`
	Actions       SkinActionRules      `yaml:"actions,omitempty" json:"actions,omitempty"`
	Schemes       SkinSchemeCollection `yaml:"schemes" json:"schemes"`
}

type SkinLayoutRules struct {
	NavPosition       string `yaml:"nav_position" json:"nav_position"`             // top-bar | left-rail | left-sidebar | bottom-dock
	MobileNav         string `yaml:"mobile_nav" json:"mobile_nav"`                 // bottom-bar | floating-pill | drawer-only
	ShellWidth        string `yaml:"shell_width" json:"shell_width"`               // contained | full-bleed
	Density           string `yaml:"density" json:"density"`                       // compact | balanced | comfortable
	MasterDetail      string `yaml:"master_detail" json:"master_detail"`           // list-left | list-right | top-bottom
	RailWidth         string `yaml:"rail_width" json:"rail_width"`                 // narrow | standard | wide
	SheetPresentation string `yaml:"sheet_presentation" json:"sheet_presentation"` // centered-modal | docked-corner | right-drawer
	HeroStyle         string `yaml:"hero_style" json:"hero_style"`                 // illustrated-banner | compact-strip | hidden
}

type SkinShapeRules struct {
	RadiusProfile string `yaml:"radius_profile" json:"radius_profile"` // sharp | subtle | rounded | pill
	CardSurface   string `yaml:"card_surface" json:"card_surface"`     // bordered-flat | soft-shadow | elevated-border
	FontFamily    string `yaml:"font_family" json:"font_family"`       // system-sans | humanist | geometric | monospace-tech
}

type SkinActionRule struct {
	Emphasis       string `yaml:"emphasis,omitempty" json:"emphasis,omitempty"`               // solid | tinted | outline | ghost
	Weight         string `yaml:"weight,omitempty" json:"weight,omitempty"`                   // medium | semibold | bold
	RadiusOverride string `yaml:"radius_override,omitempty" json:"radius_override,omitempty"` // inherit | sharp | subtle | rounded | pill
}

// SkinActionRules styles semantic action intents — never component-specific IDs.
type SkinActionRules struct {
	Primary           *SkinActionRule `yaml:"primary,omitempty" json:"primary,omitempty"`
	Secondary         *SkinActionRule `yaml:"secondary,omitempty" json:"secondary,omitempty"`
	Ghost             *SkinActionRule `yaml:"ghost,omitempty" json:"ghost,omitempty"`
	Positive          *SkinActionRule `yaml:"positive,omitempty" json:"positive,omitempty"`
	DangerMild        *SkinActionRule `yaml:"danger_mild,omitempty" json:"danger_mild,omitempty"`
	DangerDestructive *SkinActionRule `yaml:"danger_destructive,omitempty" json:"danger_destructive,omitempty"`
}

type SkinSchemeCollection struct {
	Dark  *SkinColorScheme `yaml:"dark" json:"dark"`
	Light *SkinColorScheme `yaml:"light,omitempty" json:"light,omitempty"`
}

type SkinColorScheme struct {
	Surfaces SkinSurfaces `yaml:"surfaces" json:"surfaces"`
	Borders  SkinBorders  `yaml:"borders" json:"borders"`
	Text     SkinText     `yaml:"text" json:"text"`
	Roles    SkinRoles    `yaml:"roles" json:"roles"`
}

type SkinSurfaces struct {
	Base     string `yaml:"base" json:"base"`
	Bar      string `yaml:"bar" json:"bar"`
	Panel    string `yaml:"panel" json:"panel"`
	Raised   string `yaml:"raised" json:"raised"`
	Hover    string `yaml:"hover" json:"hover"`
	Selected string `yaml:"selected" json:"selected"`
}

type SkinBorders struct {
	Default string `yaml:"default" json:"default"`
	Strong  string `yaml:"strong" json:"strong"`
}

type SkinText struct {
	Strong  string `yaml:"strong" json:"strong"`
	Default string `yaml:"default" json:"default"`
	Muted   string `yaml:"muted" json:"muted"`
}

type SkinRoles struct {
	Accent          string   `yaml:"accent" json:"accent"`
	Positive        string   `yaml:"positive" json:"positive"`
	Warning         string   `yaml:"warning" json:"warning"`
	Danger          string   `yaml:"danger" json:"danger"`
	Info            string   `yaml:"info" json:"info"`
	AI              string   `yaml:"ai" json:"ai"`
	CategoryPalette []string `yaml:"category_palette,omitempty" json:"category_palette,omitempty"`
}

func ParseSkin(data []byte) (*SkinManifest, error) {
	var s SkinManifest
	if err := yaml.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("parse skin yaml: %w", err)
	}
	if s.DefaultScheme == "" {
		s.DefaultScheme = "dark"
	}
	// Apply schema defaults when optional layout/shape fields are omitted.
	if s.Layout.NavPosition == "" {
		s.Layout.NavPosition = "top-bar"
	}
	if s.Layout.MobileNav == "" {
		s.Layout.MobileNav = "bottom-bar"
	}
	if s.Layout.ShellWidth == "" {
		s.Layout.ShellWidth = "contained"
	}
	if s.Layout.Density == "" {
		s.Layout.Density = "balanced"
	}
	if s.Layout.MasterDetail == "" {
		s.Layout.MasterDetail = "list-left"
	}
	if s.Layout.RailWidth == "" {
		s.Layout.RailWidth = "standard"
	}
	if s.Layout.SheetPresentation == "" {
		s.Layout.SheetPresentation = "centered-modal"
	}
	if s.Layout.HeroStyle == "" {
		s.Layout.HeroStyle = "illustrated-banner"
	}
	if s.Shape.RadiusProfile == "" {
		s.Shape.RadiusProfile = "rounded"
	}
	if s.Shape.CardSurface == "" {
		s.Shape.CardSurface = "bordered-flat"
	}
	if s.Shape.FontFamily == "" {
		s.Shape.FontFamily = "system-sans"
	}
	if err := s.Validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

func (s *SkinManifest) Validate() error {
	if !moduleIDPattern.MatchString(s.ID) {
		return fmt.Errorf("invalid skin id %q: must match <namespace>.<name>", s.ID)
	}
	if len(s.Name) < 2 || len(s.Name) > 60 {
		return errors.New("skin name must be between 2 and 60 characters")
	}
	if !semverPattern.MatchString(s.Version) {
		return fmt.Errorf("invalid skin semver %q", s.Version)
	}
	if s.SchemaVersion != 1 {
		return fmt.Errorf("unsupported skin schema_version %d (expected 1)", s.SchemaVersion)
	}
	if err := validateEnum("layout.nav_position", s.Layout.NavPosition, []string{"top-bar", "left-rail", "left-sidebar", "bottom-dock"}); err != nil {
		return err
	}
	if err := validateEnum("layout.mobile_nav", s.Layout.MobileNav, []string{"bottom-bar", "floating-pill", "drawer-only"}); err != nil {
		return err
	}
	if err := validateEnum("layout.shell_width", s.Layout.ShellWidth, []string{"contained", "full-bleed"}); err != nil {
		return err
	}
	if err := validateEnum("layout.density", s.Layout.Density, []string{"compact", "balanced", "comfortable"}); err != nil {
		return err
	}
	if err := validateEnum("layout.master_detail", s.Layout.MasterDetail, []string{"list-left", "list-right", "top-bottom"}); err != nil {
		return err
	}
	if err := validateEnum("layout.rail_width", s.Layout.RailWidth, []string{"narrow", "standard", "wide"}); err != nil {
		return err
	}
	if err := validateEnum("layout.sheet_presentation", s.Layout.SheetPresentation, []string{"centered-modal", "docked-corner", "right-drawer"}); err != nil {
		return err
	}
	if err := validateEnum("layout.hero_style", s.Layout.HeroStyle, []string{"illustrated-banner", "compact-strip", "hidden"}); err != nil {
		return err
	}
	if err := validateEnum("shape.radius_profile", s.Shape.RadiusProfile, []string{"sharp", "subtle", "rounded", "pill"}); err != nil {
		return err
	}
	if err := validateEnum("shape.card_surface", s.Shape.CardSurface, []string{"bordered-flat", "soft-shadow", "elevated-border"}); err != nil {
		return err
	}
	if err := validateEnum("shape.font_family", s.Shape.FontFamily, []string{"system-sans", "humanist", "geometric", "monospace-tech"}); err != nil {
		return err
	}
	if s.Schemes.Dark == nil {
		return errors.New("skin must define at least a dark color scheme")
	}
	if err := validateScheme("dark", s.Schemes.Dark); err != nil {
		return err
	}
	if s.Schemes.Light != nil {
		if err := validateScheme("light", s.Schemes.Light); err != nil {
			return err
		}
	}
	return nil
}

func validateEnum(field, val string, allowed []string) error {
	if !slices.Contains(allowed, val) {
		return fmt.Errorf("invalid %s %q: allowed %v", field, val, allowed)
	}
	return nil
}

// validateScheme checks hex format and enforces a WCAG AA (>= 4.5:1) legibility floor
// so Store skins can never render unreadable UI or hide security alerts.
func validateScheme(name string, sc *SkinColorScheme) error {
	colors := map[string]string{
		"surfaces.base":     sc.Surfaces.Base,
		"surfaces.bar":      sc.Surfaces.Bar,
		"surfaces.panel":    sc.Surfaces.Panel,
		"surfaces.raised":   sc.Surfaces.Raised,
		"surfaces.hover":    sc.Surfaces.Hover,
		"surfaces.selected": sc.Surfaces.Selected,
		"borders.default":   sc.Borders.Default,
		"borders.strong":    sc.Borders.Strong,
		"text.strong":       sc.Text.Strong,
		"text.default":      sc.Text.Default,
		"text.muted":        sc.Text.Muted,
		"roles.accent":      sc.Roles.Accent,
		"roles.positive":    sc.Roles.Positive,
		"roles.warning":     sc.Roles.Warning,
		"roles.danger":      sc.Roles.Danger,
		"roles.info":        sc.Roles.Info,
		"roles.ai":          sc.Roles.AI,
	}
	for k, v := range colors {
		if !hexColorPattern.MatchString(v) {
			return fmt.Errorf("scheme %s %s %q must be #RRGGBB hex", name, k, v)
		}
	}
	for i, c := range sc.Roles.CategoryPalette {
		if !hexColorPattern.MatchString(c) {
			return fmt.Errorf("scheme %s roles.category_palette[%d] %q must be #RRGGBB hex", name, i, c)
		}
	}

	// Enforce minimum WCAG AA readability across all primary surfaces (including hover/selected).
	surfaces := []struct{ label, hex string }{
		{"base", sc.Surfaces.Base},
		{"bar", sc.Surfaces.Bar},
		{"panel", sc.Surfaces.Panel},
		{"raised", sc.Surfaces.Raised},
		{"hover", sc.Surfaces.Hover},
		{"selected", sc.Surfaces.Selected},
	}
	texts := []struct{ label, hex string }{
		{"text.strong", sc.Text.Strong},
		{"text.default", sc.Text.Default},
		{"text.muted", sc.Text.Muted},
	}
	for _, sf := range surfaces {
		for _, tx := range texts {
			ratio := ContrastRatio(tx.hex, sf.hex)
			if ratio < 4.5 {
				return fmt.Errorf("scheme %s fails WCAG AA contrast floor: %s (%s) on surface.%s (%s) is %.2f:1 (minimum 4.5:1)",
					name, tx.label, tx.hex, sf.label, sf.hex, ratio)
			}
		}
	}
	roles := []struct{ label, hex string }{
		{"roles.accent", sc.Roles.Accent},
		{"roles.positive", sc.Roles.Positive},
		{"roles.warning", sc.Roles.Warning},
		{"roles.danger", sc.Roles.Danger},
		{"roles.info", sc.Roles.Info},
		{"roles.ai", sc.Roles.AI},
	}
	for _, rl := range roles {
		ratio := ContrastRatio(rl.hex, sc.Surfaces.Panel)
		if ratio < 4.5 {
			return fmt.Errorf("scheme %s fails WCAG AA role contrast floor: %s (%s) on surface.panel (%s) is %.2f:1 (minimum 4.5:1)",
				name, rl.label, rl.hex, sc.Surfaces.Panel, ratio)
		}
	}
	return nil
}

// ContrastRatio computes the WCAG 2.1 contrast ratio between two #RRGGBB colors.
func ContrastRatio(hexA, hexB string) float64 {
	la := relativeLuminance(hexA)
	lb := relativeLuminance(hexB)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func relativeLuminance(hex string) float64 {
	r, _ := strconv.ParseUint(hex[1:3], 16, 8)
	g, _ := strconv.ParseUint(hex[3:5], 16, 8)
	b, _ := strconv.ParseUint(hex[5:7], 16, 8)
	lin := func(c uint64) float64 {
		v := float64(c) / 255.0
		if v <= 0.03928 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}
