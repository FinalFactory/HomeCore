import { useState, type ReactNode } from 'react';
import {
  Box,
  CalendarDays,
  Check,
  Home,
  Inbox,
  KeyRound,
  Mail,
  Network,
  ShieldCheck,
  Sparkles,
  Sun,
  Moon,
} from 'lucide-react';
import {
  api,
  type ActiveSkin,
  type ApprovalItem,
  type MailAccount,
  type ModuleRecord,
  type User,
} from '../api';
import { hue, type Scheme, type SkinManifest } from '../skin';
import type { Page } from '../client';
import { Queue, Sheet, tone, useAction, useResource } from './shared';
import { Landscape } from './Landscape';

export function Picker({
  skins,
  active,
  choose,
  busy,
}: {
  skins: SkinManifest[];
  active: ActiveSkin;
  choose: (s: SkinManifest, mode: Scheme) => void;
  busy: boolean;
}) {
  const { active_skin: skin, active_scheme: scheme } = active;
  return (
    <section className="picker">
      <div className="row heading wrap">
        <h2>Skins</h2>
        <div className="row end">
          {(['dark', 'light'] as const).map((mode) => (
            <button
              key={mode}
              disabled={busy || !skin?.schemes?.[mode]}
              className={scheme === mode ? 'active' : ''}
              onClick={() => choose(skin, mode)}
            >
              {mode === 'dark' ? (
                <>
                  <Moon />
                  Dark
                </>
              ) : (
                <>
                  <Sun />
                  Light
                </>
              )}
            </button>
          ))}
        </div>
      </div>
      <div className="choices">
        {skins.map((s) => {
          if (!s?.schemes || !s.layout?.nav_position) return null;
          const mode = s.schemes[scheme] ? scheme : s.default_scheme;
          const colors = s.schemes[mode];
          if (!colors?.surfaces || !colors.roles || !colors.borders) return null;
          return (
            <button
              key={s.id}
              disabled={busy}
              className="card"
              aria-pressed={s.id === skin?.id}
              onClick={() => choose(s, mode)}
            >
              <span
                className="swatch"
                style={{ backgroundColor: colors.surfaces.base, borderColor: colors.borders.strong }}
              >
                <span style={{ backgroundColor: colors.roles.accent }} />
                <span style={{ backgroundColor: colors.roles.info }} />
              </span>
              <span className="grow">
                {s.name}
                <small className="clip">
                  {s.layout.nav_position.replaceAll('-', ' ')} · {s.layout.density}
                  {!s.schemes.light ? ' · dark only' : ''}
                </small>
              </span>
              {s.id === skin?.id && <Check />}
            </button>
          );
        })}
      </div>
    </section>
  );
}

function egress(m: ModuleRecord) {
  return (
    m.manifest.permissions.network?.egress
      ?.map((e) => e.description + (e.ports?.length ? ' (' + e.ports.join(', ') + ')' : ''))
      .join(' · ') || 'Isolated · no egress'
  );
}
const memory = (m: ModuleRecord) => m.manifest.runtime.resources?.memory_limit_mb;
function Inspector({ m, close, refresh }: { m: ModuleRecord; close: () => void; refresh: () => void }) {
  const p = m.manifest.permissions;
  const { busy, run, error } = useAction();
  const rows = [
    ['API', p.api?.join(', ')],
    ['Subscribe', p.events?.subscribe?.join(', ')],
    ['Publish', p.events?.publish?.join(', ')],
    ['Secrets', p.secrets?.join(', ')],
    ['Egress', egress(m)],
    ['RAM limit', memory(m) ? memory(m) + ' MB' : 'Unspecified'],
  ];
  return (
    <Sheet title={m.name + ' · v' + m.version} close={close}>
      <code>{m.id}</code>
      <p>{m.description}</p>
      <h3>Declared permissions</h3>
      <div className="diff">
        {rows.map(([k, v]) => (
          <div key={k} className="scope">
            <span className="label">{k}</span>
            <span>{v || 'None'}</span>
          </div>
        ))}
      </div>
      <details>
        <summary>Inspect module.yaml</summary>
        <pre>{JSON.stringify(m.manifest, null, 2)}</pre>
      </details>
      {error}
      {m.status === 'pending_approval' ? (
        <button
          className="act-positive"
          disabled={busy}
          onClick={() =>
            run(async () => {
              await api.approveModule(m.id);
              refresh();
              close();
            })
          }
        >
          <ShieldCheck />
          Approve permissions
        </button>
      ) : (
        <p>{m.status === 'active' ? 'Permissions approved' : 'Module disabled'}</p>
      )}
    </Sheet>
  );
}

interface Props {
  user: User;
  modules: ModuleRecord[];
  items: ApprovalItem[];
  accounts?: MailAccount[];
  picker: ReactNode;
  go: (page: Page) => void;
  rev: number;
  calendarRev: number;
  refresh: () => void;
}
export function Dashboard({ user, modules, items, accounts, picker, go, rev, calendarRev, refresh }: Props) {
  const network = useResource('network', api.network, rev);
  const now = new Date();
  const from = new Date(now.getFullYear(), now.getMonth(), now.getDate());
  const to = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1);
  const calendar = useResource(from.toISOString(), (signal) => api.events(from, to, signal), calendarRev);
  const unread = accounts?.reduce((n, a) => n + a.unread_count, 0);
  const healthy = modules.filter((m) => m.healthy).length;
  const events = calendar.data?.events.length;
  const stats = [
    { Icon: Mail, n: accounts?.length, label: 'Mail accounts', action: () => go('Mail') },
    { Icon: Inbox, n: unread, label: 'Unread messages', action: () => go('Mail') },
    {
      Icon: Box,
      n: healthy + ' / ' + modules.length,
      label: 'Healthy modules',
      action: () => go('Modules'),
    },
    {
      Icon: ShieldCheck,
      n: items.filter((i) => i.status === 'pending').length,
      label: 'Pending approvals',
      action: () => go('Approvals'),
    },
  ];
  return (
    <div className="home scroll grow">
      <section className="hero">
        <Landscape />
        <div className="label row">
          <Home />
          HomeCore &nbsp; / &nbsp;{' '}
          {now.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' })}
        </div>
        <h1>
          Good {now.getHours() < 12 ? 'morning' : now.getHours() < 18 ? 'afternoon' : 'evening'},{' '}
          {user.display_name.split(' ')[0]}.
        </h1>
        <div className="row">
          <button onClick={() => go('Mail')}>
            <Mail />
            {unread == null ? 'Mail' : unread + ' unread'}
          </button>{' '}
          ·{' '}
          <button onClick={() => go('Calendar')}>
            <CalendarDays />
            {events == null ? 'Calendar' : events + ' events today'}
          </button>
        </div>
      </section>
      <div className="card stats">
        {stats.map(({ Icon, n, label, action }, i) => (
          <button key={label} onClick={action}>
            <span className="ico" style={tone(hue([0, 1, 3, 6][i]))}>
              <Icon />
            </span>
            <span>
              <strong>{n ?? '—'}</strong>
              <small>{label}</small>
            </span>
          </button>
        ))}
      </div>
      <div className="grid">
        <Queue items={items} refresh={refresh} />
        <section className="card pad network stack">
          <div className="row between wrap heading">
            <h2>Private network</h2>
            <span className={'chip ' + (network.data?.state === 'connected' ? '' : 'amber')}>
              <ShieldCheck />
              {network.data?.state ?? (network.error ? 'Offline' : 'Checking…')}
            </span>
          </div>
          <div className="row line">
            <span className="ico">
              <Network />
            </span>
            <div className="grow">
              <b>Tailscale</b>
              <small className="clip">
                {network.data?.url ?? (network.error ? 'Module unavailable' : 'No active network address')}
              </small>
            </div>
            <button className="link" onClick={refresh}>
              Refresh
            </button>
          </div>
        </section>
      </div>
      <Modules modules={modules} refresh={refresh} />
      {picker}
    </div>
  );
}

export function Modules({ modules, refresh }: Pick<Props, 'modules' | 'refresh'>) {
  const [inspect, setInspect] = useState<ModuleRecord>();
  const healthy = modules.filter((m) => m.healthy).length;
  return (
    <>
      <section id="modules">
        <div className="row heading wrap">
          <h2>Modules & permissions</h2>
          <span className="chip">{healthy} healthy</span>
        </div>
        <div className="modules">
          {modules.map((m, i) => {
            const Icon =
              (
                {
                  'core.mail': Mail,
                  'core.calendar': CalendarDays,
                  'core.llm-sorter': Sparkles,
                  'core.tailscale': Network,
                } as Record<string, typeof Box>
              )[m.id] ?? Box;
            return (
              <button className="module stack card" key={m.id} onClick={() => setInspect(m)}>
                <span className="row">
                  <span className="ico" style={tone(hue(i))}>
                    <Icon />
                  </span>
                  <b className="clip">{m.name}</b>
                  <span
                    title={m.healthy ? 'Healthy' : 'Offline'}
                    className={'dot ' + (m.healthy ? '' : 'amber')}
                  />
                  <small className="mono">{memory(m) ? memory(m) + ' MB' : '—'}</small>
                </span>
                <span className="meta">
                  <span className="row">
                    <KeyRound />
                    {m.status === 'pending_approval'
                      ? 'Review permissions'
                      : (m.manifest.permissions.api?.length ?? 0) + ' API scopes'}{' '}
                    · {m.healthy ? 'Online' : 'Offline'}
                  </span>
                  <span className="row">
                    <Network />
                    <span className="clip">{egress(m)}</span>
                  </span>
                </span>
              </button>
            );
          })}
        </div>
        {!modules.length && <p>No modules registered.</p>}
      </section>
      {inspect && <Inspector m={inspect} close={() => setInspect(undefined)} refresh={refresh} />}
    </>
  );
}
