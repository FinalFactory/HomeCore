export type Scheme = 'dark' | 'light';
type Radius = 'sharp' | 'subtle' | 'rounded' | 'pill';
type Colors = {
  surfaces: Record<'base' | 'bar' | 'panel' | 'raised' | 'hover' | 'selected', string>;
  borders: { default: string; strong: string };
  text: { strong: string; default: string; muted: string };
  roles: Record<'accent' | 'positive' | 'danger' | 'warning' | 'info' | 'ai', string> & {
    category_palette?: string[];
  };
};
type Action = {
  emphasis?: 'solid' | 'outline' | 'ghost' | 'tinted';
  weight?: 'medium' | 'semibold' | 'bold';
  radius_override?: Radius | 'inherit';
};
const defaults = {
  primary: 'solid',
  secondary: 'outline',
  ghost: 'ghost',
  positive: 'tinted',
  danger_mild: 'outline',
  danger_destructive: 'solid',
} as const;
type Intent = keyof typeof defaults;
export interface SkinManifest {
  id: string;
  name: string;
  description?: string;
  default_scheme: Scheme;
  version: string;
  schema_version: number;
  author?: string;
  layout: {
    nav_position: 'top-bar' | 'left-rail' | 'left-sidebar' | 'bottom-dock';
    mobile_nav: 'bottom-bar' | 'floating-pill' | 'drawer-only';
    shell_width: 'contained' | 'full-bleed';
    density: 'compact' | 'balanced' | 'comfortable';
    master_detail: 'list-left' | 'list-right' | 'top-bottom';
    rail_width: 'narrow' | 'standard' | 'wide';
    sheet_presentation: 'centered-modal' | 'docked-corner' | 'right-drawer';
    hero_style: 'illustrated-banner' | 'compact-strip' | 'hidden';
  };
  shape: {
    radius_profile: Radius;
    card_surface: 'bordered-flat' | 'soft-shadow' | 'elevated-border';
    font_family: 'system-sans' | 'humanist' | 'geometric' | 'monospace-tech';
  };
  actions?: Partial<Record<Intent, Action>>;
  schemes: { dark: Colors; light?: Colors };
}

const hues = ['blue', 'purple', 'peach', 'green', 'rose', 'cyan', 'gold'];
export const hue = (i: number) => 'var(--hue-' + hues[i % hues.length] + ')';
const radii = { inherit: 'var(--radius-sm)', sharp: '0', subtle: '4px', rounded: '8px', pill: '999px' };

function luminance(hex: string) {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const v = parseInt(hex.slice(i, i + 2), 16) / 255;
    return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r + 0.7152 * g + 0.0722 * b;
}

function ink(hex: string) {
  return luminance(hex) > 0.179 ? '#000000' : '#ffffff';
}

// Some light skins have a strong border below 3:1 against raised controls.
export function controlBorder(strong: string, fallback: string, surfaces: string[]) {
  const border = luminance(strong) + 0.05;
  return surfaces.every((surface) => {
    const background = luminance(surface) + 0.05;
    return Math.max(border, background) / Math.min(border, background) >= 3;
  })
    ? strong
    : fallback;
}

export function applySkin(skin: SkinManifest, requested: Scheme, root = document.documentElement) {
  // Validate and stage the full skin before changing the live page.
  const staged = document.createElement('div');
  stageSkin(skin, requested, staged);
  Object.assign(root.dataset, staged.dataset);
  root.classList.toggle('light', staged.classList.contains('light'));
  for (const key of Array.from(staged.style)) {
    root.style.setProperty(key, staged.style.getPropertyValue(key));
  }
}

function stageSkin(skin: SkinManifest, requested: Scheme, root: HTMLElement) {
  const scheme = skin.schemes[requested] ? requested : 'dark';
  const { surfaces, borders, text, roles } = skin.schemes[scheme]!;
  const { layout: l, shape: s } = skin;
  Object.assign(root.dataset, {
    scheme,
    nav: l.nav_position,
    mobileNav: l.mobile_nav,
    shellWidth: l.shell_width,
    density: l.density,
    masterDetail: l.master_detail,
    railWidth: l.rail_width,
    sheet: l.sheet_presentation,
    hero: l.hero_style,
    radius: s.radius_profile,
    card: s.card_surface,
    font: s.font_family,
  });
  root.classList.toggle('light', scheme === 'light');
  const set = (key: string, value: string) => root.style.setProperty('--' + key, value);
  const color = (key: string, value: string) => {
    if (!/^#[0-9a-f]{6}$/i.test(value)) throw new Error('Invalid skin color');
    set(key, value);
  };
  for (const key of ['base', 'bar', 'panel', 'raised', 'hover', 'selected'] as const)
    color('surface-' + key, surfaces[key]);
  color('border', borders.default);
  color('border-strong', controlBorder(borders.strong, text.muted, Object.values(surfaces)));
  color('text', text.default);
  color('text-strong', text.strong);
  color('text-muted', text.muted);
  for (const key of ['accent', 'positive', 'warning', 'danger', 'info', 'ai'] as const)
    color(key, roles[key]);
  const palette = roles.category_palette?.length
    ? roles.category_palette
    : [roles.info, roles.ai, roles.warning, roles.positive, roles.danger];
  hues.forEach((name, i) => color('hue-' + name, palette[i % palette.length]));
  for (let i = 0; i < 12; i++) color('hue-' + i, palette[i % palette.length]);
  set('on-accent', ink(roles.accent));
  for (const intent of Object.keys(defaults) as Intent[]) {
    const rule = skin.actions?.[intent];
    const tone = intent.startsWith('danger')
      ? roles.danger
      : intent === 'positive'
        ? roles.positive
        : intent === 'primary'
          ? roles.accent
          : text.default;
    const style = rule?.emphasis ?? defaults[intent];
    const prefix = 'act-' + intent.replace('_', '-') + '-';
    set(
      prefix + 'bg',
      style === 'solid'
        ? tone
        : style === 'tinted'
          ? 'color-mix(in srgb, ' + tone + ' 14%, transparent)'
          : 'transparent',
    );
    set(prefix + 'fg', style === 'solid' ? ink(tone) : tone);
    set(
      prefix + 'border',
      style === 'outline' ? (intent === 'secondary' ? 'var(--border-strong)' : tone) : 'transparent',
    );
    set(prefix + 'weight', { medium: '500', semibold: '600', bold: '700' }[rule?.weight ?? 'semibold']);
    set(prefix + 'radius', radii[rule?.radius_override ?? 'inherit']);
  }
}
