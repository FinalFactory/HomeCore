import { useState, type ReactNode } from 'react';
import {
  Box,
  CalendarDays,
  Check,
  Download,
  Home,
  Inbox,
  KeyRound,
  Mail,
  Network,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ShieldCheck,
  Sparkles,
  Square,
  Sun,
  Moon,
  Trash2,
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
function Inspector({
  m,
  dockerAvailable,
  close,
  refresh,
}: {
  m: ModuleRecord;
  dockerAvailable?: boolean;
  close: () => void;
  refresh: () => void;
}) {
  const p = m.manifest.permissions;
  const { busy, run, error } = useAction();
  const [imageOverride, setImageOverride] = useState(m.container?.image ?? m.manifest.runtime.image ?? '');
  const [ollamaUrl, setOllamaUrl] = useState('http://host.docker.internal:11434');
  const [ollamaModel, setOllamaModel] = useState('qwen2.5:7b');
  const [tailscaleKey, setTailscaleKey] = useState('');
  const [syncDays, setSyncDays] = useState('30');
  const isContainer = m.manifest.runtime.type === 'container';
  const rows = [
    ['Runtime', isContainer ? m.manifest.runtime.image || 'Container' : m.endpoint || 'External'],
    ['Container', m.container ? `${m.container.name} · ${m.container.status}` : isContainer ? 'Not installed' : 'External'],
    ['API', p.api?.join(', ')],
    ['Subscribe', p.events?.subscribe?.join(', ')],
    ['Publish', p.events?.publish?.join(', ')],
    ['Secrets', p.secrets?.join(', ')],
    ['Egress', egress(m)],
    ['RAM limit', memory(m) ? memory(m) + ' MB' : 'Unspecified'],
  ];

  function collectEnv(): Record<string, string> {
    const env: Record<string, string> = {};
    if (m.id === 'core.llm-sorter') {
      if (ollamaUrl.trim()) env.OLLAMA_URL = ollamaUrl.trim();
      if (ollamaModel.trim()) env.OLLAMA_MODEL = ollamaModel.trim();
    } else if (m.id === 'core.tailscale' && tailscaleKey.trim()) {
      env.TAILSCALE_AUTH_KEY = tailscaleKey.trim();
    } else if (m.id === 'core.mail' && syncDays.trim()) {
      env.MAIL_INITIAL_SYNC_DAYS = syncDays.trim();
    }
    return env;
  }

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
      {dockerAvailable && isContainer && !m.container && (
        <div className="stack">
          <h3>Container configuration</h3>
          <label>
            Container image
            <input value={imageOverride} onChange={(e) => setImageOverride(e.target.value)} />
          </label>
          {m.id === 'core.llm-sorter' && (
            <>
              <label>
                Ollama URL
                <input value={ollamaUrl} onChange={(e) => setOllamaUrl(e.target.value)} />
              </label>
              <label>
                Ollama model
                <input value={ollamaModel} onChange={(e) => setOllamaModel(e.target.value)} />
              </label>
            </>
          )}
          {m.id === 'core.tailscale' && (
            <label>
              Tailscale Auth Key (optional)
              <input
                type="password"
                placeholder="tskey-auth-..."
                value={tailscaleKey}
                onChange={(e) => setTailscaleKey(e.target.value)}
              />
            </label>
          )}
          {m.id === 'core.mail' && (
            <label>
              Initial sync window (days)
              <input value={syncDays} onChange={(e) => setSyncDays(e.target.value)} />
            </label>
          )}
        </div>
      )}
      <details>
        <summary>Inspect module.yaml</summary>
        <pre>{JSON.stringify(m.manifest, null, 2)}</pre>
      </details>
      {error}
      <div className="row wrap">
        {m.status === 'pending_approval' && (!dockerAvailable || !isContainer) && (
          <button
            className="act-positive"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.approveModule(m.id, m.manifest_sha256);
                refresh();
                close();
              })
            }
          >
            <ShieldCheck />
            Approve permissions
          </button>
        )}
        {dockerAvailable && isContainer && !m.container && (
          <button
            className="act-primary"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.installModule(m.id, {
                  manifest_sha256: m.manifest_sha256,
                  image: imageOverride.trim() || undefined,
                  env: collectEnv(),
                });
                refresh();
                close();
              })
            }
          >
            <Download />
            {busy ? 'Pulling & starting…' : 'Install & Start'}
          </button>
        )}
        {dockerAvailable && isContainer && m.container && (
          <>
            {m.container.state === 'running' ? (
              <>
                <button
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.restartModule(m.id);
                      refresh();
                      close();
                    })
                  }
                >
                  <RotateCw />
                  Restart
                </button>
                <button
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.stopModule(m.id);
                      refresh();
                      close();
                    })
                  }
                >
                  <Square />
                  Stop
                </button>
              </>
            ) : (
              <button
                className="act-positive"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    await api.startModule(m.id);
                    refresh();
                    close();
                  })
                }
              >
                <Play />
                Start
              </button>
            )}
            <button
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.updateModule(m.id);
                  refresh();
                  close();
                })
              }
            >
              <RefreshCw />
              {busy ? 'Updating…' : 'Update'}
            </button>
            <button
              className="act-danger"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  await api.uninstallModule(m.id, false);
                  refresh();
                  close();
                })
              }
            >
              <Trash2 />
              Remove container
            </button>
          </>
        )}
      </div>
      {!dockerAvailable && isContainer && (
        <small>
          Mount <code>/var/run/docker.sock</code> into Core to install, update, and manage sibling module containers
          from this dashboard.
        </small>
      )}
    </Sheet>
  );
}

function AddModuleSheet({ close, refresh }: { close: () => void; refresh: () => void }) {
  const { busy, run, error } = useAction();
  const [yamlText, setYamlText] = useState('');
  const [endpoint, setEndpoint] = useState('');
  return (
    <Sheet title="Register custom module" close={close}>
      <p>Paste a HomeCore <code>module.yaml</code> manifest (container image or external HTTP service).</p>
      <label>
        module.yaml
        <textarea
          rows={10}
          placeholder="id: community.zeroaggro&#10;name: ZeroAggro&#10;version: 0.1.0&#10;runtime:&#10;  type: container&#10;  image: ghcr.io/finalfactory/zeroaggro:latest&#10;  port: 8090"
          value={yamlText}
          onChange={(e) => setYamlText(e.target.value)}
        />
      </label>
      <label>
        Endpoint override (optional, for external modules)
        <input placeholder="http://zeroaggro:8090" value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
      </label>
      {error}
      <button
        className="act-primary"
        disabled={busy || !yamlText.trim()}
        onClick={() =>
          run(async () => {
            await api.registerModule(yamlText, endpoint.trim() || undefined);
            refresh();
            close();
          })
        }
      >
        <Plus />
        Register module
      </button>
    </Sheet>
  );
}

interface Props {
  user: User;
  modules: ModuleRecord[];
  dockerAvailable?: boolean;
  dockerError?: string;
  items: ApprovalItem[];
  accounts?: MailAccount[];
  picker: ReactNode;
  go: (page: Page) => void;
  rev: number;
  calendarRev: number;
  refresh: () => void;
}
export function Dashboard({
  user,
  modules,
  dockerAvailable,
  dockerError,
  items,
  accounts,
  picker,
  go,
  rev,
  calendarRev,
  refresh,
}: Props) {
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
      <Modules
        modules={modules}
        dockerAvailable={dockerAvailable}
        dockerError={dockerError}
        refresh={refresh}
      />
      {picker}
    </div>
  );
}

export function Modules({
  modules,
  dockerAvailable,
  dockerError,
  refresh,
}: Pick<Props, 'modules' | 'dockerAvailable' | 'dockerError' | 'refresh'>) {
  const [inspect, setInspect] = useState<ModuleRecord>();
  const [adding, setAdding] = useState(false);
  const healthy = modules.filter((m) => m.healthy).length;
  return (
    <>
      <section id="modules">
        <div className="row heading wrap">
          <h2>Modules & Store</h2>
          <span className="chip">{healthy} healthy</span>
          <span
            className={'chip ' + (dockerAvailable ? '' : 'amber')}
            title={dockerAvailable ? 'Core manages sibling containers via Docker Engine' : dockerError || 'Docker socket not mounted'}
          >
            {dockerAvailable ? 'Docker orchestrator ready' : 'External / Compose mode'}
          </span>
          <button className="end" onClick={() => setAdding(true)}>
            <Plus />
            Add module
          </button>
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
            const stateLabel = m.healthy
              ? 'Online'
              : m.container
                ? m.container.state === 'running'
                  ? 'Starting…'
                  : 'Stopped'
                : dockerAvailable && m.manifest.runtime.type === 'container'
                  ? 'Installable'
                  : 'Offline';
            return (
              <button className="module stack card" key={m.id} onClick={() => setInspect(m)}>
                <span className="row">
                  <span className="ico" style={tone(hue(i))}>
                    <Icon />
                  </span>
                  <b className="clip">{m.name}</b>
                  <span
                    title={stateLabel}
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
                    · {stateLabel}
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
      {inspect && (
        <Inspector
          m={inspect}
          dockerAvailable={dockerAvailable}
          close={() => setInspect(undefined)}
          refresh={refresh}
        />
      )}
      {adding && <AddModuleSheet close={() => setAdding(false)} refresh={refresh} />}
    </>
  );
}
