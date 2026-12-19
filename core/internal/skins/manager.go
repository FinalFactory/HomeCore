package skins

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"unicode/utf8"

	sdk "github.com/homecore/homecore/sdk/go"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"gopkg.in/yaml.v3"
)

const DefaultID = "core.forest-dusk"
const MaxSize = 64 << 10

var (
	ErrInvalid     = errors.New("invalid skin")
	ErrInstalled   = errors.New("skin already installed")
	ErrUnavailable = errors.New("unknown skin or unavailable scheme")
)

type Manager struct{ db *pgxpool.Pool }

func New(db *pgxpool.Pool) *Manager { return &Manager{db} }

// ParseSkin enforces the SDK's color, contrast, layout and shape rules.
// Also reject extension fields, extra documents and unchecked action values.
func parse(raw []byte) (*sdk.SkinManifest, error) {
	if len(raw) > MaxSize {
		return nil, errors.New("manifest too large")
	}
	s, err := sdk.ParseSkin(raw)
	if err != nil {
		return nil, err
	}
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	if err := d.Decode(&sdk.SkinManifest{}); err != nil {
		return nil, err
	}
	if d.Decode(new(yaml.Node)) != io.EOF {
		return nil, errors.New("expected one YAML document")
	}
	if !supports(s, s.DefaultScheme) {
		return nil, errors.New("invalid default_scheme")
	}
	if utf8.RuneCountInString(s.Author) > 80 || utf8.RuneCountInString(s.Description) > 240 {
		return nil, errors.New("skin metadata too long")
	}
	for _, sc := range []*sdk.SkinColorScheme{s.Schemes.Dark, s.Schemes.Light} {
		if sc != nil && sc.Roles.CategoryPalette != nil && (len(sc.Roles.CategoryPalette) < 4 || len(sc.Roles.CategoryPalette) > 12) {
			return nil, errors.New("category_palette requires 4 to 12 colors")
		}
	}
	a := s.Actions
	for _, rule := range []*sdk.SkinActionRule{a.Primary, a.Secondary, a.Ghost, a.Positive, a.DangerMild, a.DangerDestructive} {
		if rule != nil && (!slices.Contains([]string{"", "solid", "tinted", "outline", "ghost"}, rule.Emphasis) ||
			!slices.Contains([]string{"", "medium", "semibold", "bold"}, rule.Weight) ||
			!slices.Contains([]string{"", "inherit", "sharp", "subtle", "rounded", "pill"}, rule.RadiusOverride)) {
			return nil, errors.New("invalid action style")
		}
	}
	return s, nil
}

func supports(s *sdk.SkinManifest, scheme string) bool {
	return scheme == "dark" || scheme == "light" && s.Schemes.Light != nil
}

func (m *Manager) Load(ctx context.Context, dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name(), "skin.yaml")
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := m.install(ctx, raw, true); err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
	}
	// A persistent installation may already have skins without a mounted directory.
	if _, _, err := m.Active(ctx, ""); err != nil {
		return fmt.Errorf("no usable skin in %s: %w", dir, err)
	}
	return nil
}

func (m *Manager) Install(ctx context.Context, raw []byte) (*sdk.SkinManifest, error) {
	return m.install(ctx, raw, false)
}

func (m *Manager) install(ctx context.Context, raw []byte, bundled bool) (*sdk.SkinManifest, error) {
	s, err := parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	// Only trusted bundled files may replace an existing skin.
	tag, err := m.db.Exec(ctx, `INSERT INTO skins(id,skin_yaml,manifest) VALUES($1,$2,$3)
 ON CONFLICT(id) DO UPDATE SET skin_yaml=EXCLUDED.skin_yaml,manifest=EXCLUDED.manifest WHERE $4::boolean`, s.ID, string(raw), s, bundled)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, ErrInstalled
	}
	return s, nil
}

func (m *Manager) List(ctx context.Context) ([]sdk.SkinManifest, error) {
	rows, err := m.db.Query(ctx, `SELECT manifest FROM skins ORDER BY id=$1 DESC,id`, DefaultID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[sdk.SkinManifest])
}

func (m *Manager) Active(ctx context.Context, user string) (*sdk.SkinManifest, string, error) {
	var s sdk.SkinManifest
	var scheme string
	err := m.db.QueryRow(ctx, `SELECT s.manifest,COALESCE(p.scheme,'') FROM skins s
 LEFT JOIN user_preferences p ON p.skin_id=s.id AND p.user_id=$1
 ORDER BY p.user_id IS NOT NULL DESC,s.id=$2 DESC,s.id LIMIT 1`, user, DefaultID).Scan(&s, &scheme)
	if err != nil {
		return nil, "", err
	}
	if !supports(&s, scheme) {
		scheme = s.DefaultScheme
	}
	return &s, scheme, nil
}

func (m *Manager) SetActive(ctx context.Context, user, id, scheme string) error {
	if scheme != "light" && scheme != "dark" {
		return ErrUnavailable
	}
	tag, err := m.db.Exec(ctx, `INSERT INTO user_preferences(user_id,skin_id,scheme)
 SELECT $1,id,$3::text FROM skins WHERE id=$2 AND manifest->'schemes' ? $3::text
 ON CONFLICT(user_id) DO UPDATE SET skin_id=EXCLUDED.skin_id,scheme=EXCLUDED.scheme`, user, id, scheme)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrUnavailable
	}
	return nil
}
