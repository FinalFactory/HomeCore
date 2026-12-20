import { Check, Moon, Sun } from 'lucide-react';
import type { ActiveSkin } from '../../api';
import type { Scheme, SkinManifest } from '../../skin';
import { Badge, Notice, Segmented } from '../shared';

interface Props {
  skins?: SkinManifest[];
  skinsError?: string;
  active: ActiveSkin;
  choose: (skin: SkinManifest, scheme: Scheme) => void;
  busy: boolean;
  retry: () => void;
}

const words = (value: string) => value.replaceAll('-', ' ');
const roleNames = ['accent', 'positive', 'warning', 'danger', 'info', 'ai'] as const;

/** A miniature of the shell, drawn in the skin's own colours and nav position. */
function Preview({ skin, scheme }: { skin: SkinManifest; scheme: Scheme }) {
  const colors = skin.schemes[scheme] ?? skin.schemes.dark;
  const { surfaces, borders, roles, text } = colors;
  const side = skin.layout.nav_position === 'left-rail' || skin.layout.nav_position === 'left-sidebar';
  const radius = { sharp: 0, subtle: 2, rounded: 4, pill: 7 }[skin.shape.radius_profile];
  return (
    <span
      className={'skinPreview' + (side ? ' side' : '')}
      style={{ background: surfaces.base, borderColor: borders.default }}
      aria-hidden="true"
    >
      <span className="bar" style={{ background: surfaces.bar, borderColor: borders.default }}>
        <i style={{ background: roles.accent, borderRadius: radius }} />
        <i style={{ background: text.muted, borderRadius: radius }} />
        <i style={{ background: text.muted, borderRadius: radius }} />
      </span>
      <span className="body">
        <span className="block wide" style={{ background: surfaces.panel, borderColor: borders.default, borderRadius: radius }}>
          <i style={{ background: text.strong, borderRadius: radius }} />
          <i style={{ background: roles.accent, borderRadius: radius }} />
        </span>
        <span className="block" style={{ background: surfaces.panel, borderColor: borders.default, borderRadius: radius }}>
          <i style={{ background: roles.info, borderRadius: radius }} />
        </span>
        <span className="block" style={{ background: surfaces.panel, borderColor: borders.default, borderRadius: radius }}>
          <i style={{ background: roles.warning, borderRadius: radius }} />
        </span>
      </span>
    </span>
  );
}

export function AppearanceSection({ skins, skinsError, active, choose, busy, retry }: Props) {
  const { active_skin: skin, active_scheme: scheme } = active;
  const gallery = (skins?.length ? skins : [skin]).filter(
    (s) => s?.schemes?.dark?.surfaces && s.schemes.dark.roles && s.layout?.nav_position && s.shape,
  );
  return (
    <>
      <section className="card">
        <div className="settingRow">
          <div className="grow">
            <h2>Color scheme</h2>
            <small>
              {skin.schemes.light
                ? 'Applies to every device signed in to this HomeCore.'
                : skin.name + ' is a dark-only skin. Pick another skin to use a light scheme.'}
            </small>
          </div>
          <Segmented
            label="Color scheme"
            value={scheme}
            onChange={(mode) => mode !== scheme && choose(skin, mode)}
            options={[
              { value: 'dark', label: 'Dark', icon: <Moon />, disabled: busy },
              {
                value: 'light',
                label: 'Light',
                icon: <Sun />,
                disabled: busy || !skin.schemes.light,
                title: skin.schemes.light ? undefined : 'This skin only supports dark mode',
              },
            ]}
          />
        </div>
      </section>

      <section aria-labelledby="skins-heading">
        <div className="sectionHead">
          <h2 id="skins-heading">Skins</h2>
          <span className="count">{gallery.length}</span>
        </div>
        <p className="lede">
          A skin sets colours, navigation placement, density and corner style for Core and every module at once.
        </p>
        {skinsError && (
          <Notice tone="warning">
            Couldn’t load the skin gallery ({skinsError}).{' '}
            <button className="link" onClick={retry}>
              Retry
            </button>
          </Notice>
        )}
        <div className="skins">
          {gallery.map((s) => {
            const mode: Scheme = s.schemes[scheme] ? scheme : 'dark';
            const selected = s.id === skin.id;
            const roles = s.schemes[mode]!.roles;
            return (
              <button
                key={s.id}
                className="card skinCard"
                disabled={busy}
                aria-pressed={selected}
                onClick={() => !selected && choose(s, mode)}
              >
                <Preview skin={s} scheme={mode} />
                <span className="row between">
                  <b className="clip">{s.name}</b>
                  {selected ? (
                    <Badge tone="accent">
                      <Check />
                      Active
                    </Badge>
                  ) : (
                    <small>v{s.version}</small>
                  )}
                </span>
                {s.description && <small className="clamp">{s.description}</small>}
                <span className="swatches" aria-hidden="true">
                  {roleNames.map((role) => (
                    <i key={role} style={{ background: roles[role] }} title={role} />
                  ))}
                </span>
                <span className="tags">
                  <span className="tag">{words(s.layout.nav_position)}</span>
                  <span className="tag">{s.layout.density}</span>
                  <span className="tag">{s.shape.radius_profile} corners</span>
                  <span className="tag">{s.schemes.light ? 'dark + light' : 'dark only'}</span>
                </span>
              </button>
            );
          })}
        </div>
      </section>
    </>
  );
}
