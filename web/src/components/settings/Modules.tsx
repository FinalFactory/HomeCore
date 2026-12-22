import { useEffect, useRef, useState } from 'react';
import {
  ArrowUpRight,
  Download,
  FileCode,
  KeyRound,
  Network,
  Package,
  Play,
  Plus,
  RefreshCw,
  RotateCcw,
  RotateCw,
  ScrollText,
  ShieldCheck,
  SlidersHorizontal,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { api, type ModuleRecord, type ModuleUpdateStatus, type NavEntry } from '../../api';
import {
  configChanges,
  configFields,
  egressLabel,
  egressSummary,
  frameable,
  imageRef,
  installEnv,
  installFields,
  isContainer,
  logLines,
  modulePath,
  moduleState,
  partitionModules,
  updateBadgeLabel,
  type Route,
} from '../../client';
import { hue } from '../../skin';
import { Badge, CopyButton, ModuleIcon, Notice, Segmented, Sheet, tone, useAction, useResource } from '../shared';

interface Props {
  modules: ModuleRecord[];
  nav: NavEntry[];
  dockerAvailable?: boolean;
  dockerError?: string;
  refresh: () => void;
  navigate: (route: Route) => void;
}

type Open = { kind: 'review' | 'remove' | 'config' | 'logs'; module: ModuleRecord } | { kind: 'register' };

const memory = (m: ModuleRecord) => m.manifest.runtime.resources?.memory_limit_mb;
const iconOf = (m: ModuleRecord, nav: NavEntry[]) =>
  nav.find((n) => n.module_id === m.id)?.icon ?? m.manifest.ui?.nav_items?.[0]?.icon;
/** Core can pull and start this module itself. */
const installable = (m: ModuleRecord, docker?: boolean) => !!docker && isContainer(m) && !m.container;

export function ModulesSection({ modules, nav, dockerAvailable, dockerError, refresh, navigate }: Props) {
  const [open, setOpen] = useState<Open>();
  const [working, setWorking] = useState('');
  const [updateMap, setUpdateMap] = useState<Record<string, ModuleUpdateStatus>>({});
  const [checkedAt, setCheckedAt] = useState<string>('');
  const [autoCheck, setAutoCheck] = useState<boolean>(true);
  const [updateNote, setUpdateNote] = useState<{ tone: 'info' | 'positive' | 'warning'; text: string }>();
  const { run, busy, error } = useAction();
  const { installed, catalog } = partitionModules(modules);
  const entries = frameable(nav);
  const close = () => setOpen(undefined);

  useEffect(() => {
    let active = true;
    api
      .getModuleUpdates()
      .then((state) => {
        if (!active) return;
        setAutoCheck(state.auto_check_enabled);
        if (state.last_report) {
          const next: Record<string, ModuleUpdateStatus> = {};
          for (const item of state.last_report.results) next[item.module_id] = item;
          setUpdateMap(next);
          setCheckedAt(state.last_report.checked_at);
        }
      })
      .catch(() => {});
    return () => {
      active = false;
    };
  }, []);

  const managedInstalled = installed.filter((m) => !!dockerAvailable && isContainer(m) && !!m.container);
  const updatableIds = managedInstalled
    .filter((m) => {
      const u = updateMap[m.id];
      return (u?.update_available && !u.blocked_by_core) || u?.force_update_required || m.core_compatibility === 'core_too_high';
    })
    .map((m) => m.id);

  const toggleAutoCheck = (enabled: boolean) =>
    run(async () => {
      setAutoCheck(enabled);
      const saved = await api.setAutoUpdateCheck(enabled);
      setAutoCheck(saved.auto_check_enabled);
    });

  const act = (m: ModuleRecord, label: string, work: () => Promise<unknown>) =>
    run(async () => {
      setWorking(m.id + ':' + label);
      try {
        await work();
        if (label === 'update') {
          setUpdateMap((prev) =>
            prev[m.id]
              ? {
                  ...prev,
                  [m.id]: {
                    ...prev[m.id],
                    installed_version: undefined,
                    available_version: undefined,
                    update_available: false,
                    force_update_required: false,
                    compatibility: 'ok',
                    compatibility_message: undefined,
                    error: undefined,
                  },
                }
              : prev,
          );
        }
        refresh();
      } finally {
        setWorking('');
      }
    });

  const checkAllUpdates = () =>
    run(async () => {
      setWorking('all:check');
      setUpdateNote(undefined);
      try {
        const report = await api.checkModuleUpdates();
        const next: Record<string, ModuleUpdateStatus> = {};
        for (const item of report.results) next[item.module_id] = item;
        setUpdateMap(next);
        setCheckedAt(report.checked_at);
        const failed = report.results.filter((r) => r.error).length;
        if (report.updates_available > 0) {
          setUpdateNote({
            tone: 'info',
            text: `${report.updates_available} module ${report.updates_available === 1 ? 'update' : 'updates'} available.`,
          });
        } else if (failed > 0) {
          setUpdateNote({
            tone: 'warning',
            text: `Checked ${report.results.length} module${report.results.length === 1 ? '' : 's'}; ${failed} could not reach the registry.`,
          });
        } else {
          setUpdateNote({
            tone: 'positive',
            text: `All ${report.results.length} installed module${report.results.length === 1 ? '' : 's'} are up to date.`,
          });
        }
      } finally {
        setWorking('');
      }
    });

  const updateAll = () =>
    run(async () => {
      setWorking('all:update');
      setUpdateNote(undefined);
      try {
        const res = await api.updateAllModules(updatableIds.length ? updatableIds : undefined, false);
        setUpdateMap((prev) => {
          const next = { ...prev };
          for (const item of res.results) {
            if (item.updated && next[item.module_id]) {
              next[item.module_id] = {
                ...next[item.module_id],
                installed_version: undefined,
                available_version: undefined,
                update_available: false,
                force_update_required: false,
                compatibility: 'ok',
                compatibility_message: undefined,
                error: undefined,
              };
            } else if (item.error && next[item.module_id]) {
              next[item.module_id] = { ...next[item.module_id], error: item.error };
            }
          }
          return next;
        });
        if (res.failed > 0) {
          setUpdateNote({
            tone: 'warning',
            text: `Updated ${res.updated} module${res.updated === 1 ? '' : 's'}; ${res.failed} failed.`,
          });
        } else if (res.updated > 0) {
          setUpdateNote({
            tone: 'positive',
            text: `Updated ${res.updated} module${res.updated === 1 ? '' : 's'} cleanly.`,
          });
        } else {
          setUpdateNote({ tone: 'positive', text: 'All modules are already up to date.' });
        }
        refresh();
      } finally {
        setWorking('');
      }
    });

  return (
    <>
      {!dockerAvailable && (
        <Notice tone="warning">
          <b>Docker engine not connected.</b> Core can’t install, start or update module containers from here; modules
          started by Compose still work.{' '}
          <button className="link" onClick={() => navigate({ page: 'settings', section: 'system' })}>
            See System &amp; Engine
          </button>
          {dockerError && <code className="block">{dockerError}</code>}
        </Notice>
      )}
      {error}

      <section aria-labelledby="installed-heading">
        <div className="sectionHead">
          <h2 id="installed-heading">Installed</h2>
          <span className="count">{installed.length}</span>
          <div className="tools end">
            {managedInstalled.length > 0 && (
              <>
                <label className="row" style={{ gap: '6px', fontSize: 'var(--type-caption)', color: 'var(--text-muted)', cursor: 'pointer' }}>
                  <input
                    type="checkbox"
                    checked={autoCheck}
                    disabled={busy}
                    onChange={(e) => toggleAutoCheck(e.target.checked)}
                  />
                  Daily check
                </label>
                <button className="act-secondary" disabled={busy} onClick={checkAllUpdates}>
                  <RefreshCw />
                  {working === 'all:check' ? 'Checking…' : 'Check for updates'}
                </button>
              </>
            )}
            {updatableIds.length > 0 && (
              <button className="act-primary" disabled={busy} onClick={updateAll}>
                <Download />
                {working === 'all:update' ? 'Updating…' : `Update all (${updatableIds.length})`}
              </button>
            )}
            <button className="act-secondary" onClick={() => setOpen({ kind: 'register' })}>
              <Plus />
              Register custom module
            </button>
          </div>
        </div>
        {updateNote && (
          <Notice tone={updateNote.tone}>
            {updateNote.text}
            {checkedAt ? ` Checked ${new Date(checkedAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' })}.` : ''}
          </Notice>
        )}
        {!installed.length && (
          <div className="card quiet tall">
            <Download />
            <span>Nothing installed yet. Pick a module from the store below.</span>
          </div>
        )}
        <div className="moduleList">
          {installed.map((m, i) => {
            const state = moduleState(m);
            const entry = entries.find((n) => n.module_id === m.id);
            const target = entry && m.healthy && m.status === 'active' ? modulePath(entry.path, m.id) : undefined;
            const running = m.container?.state === 'running';
            const managed = !!dockerAvailable && isContainer(m) && !!m.container;
            const upd = updateMap[m.id];
            const installedVer = m.installed_version || m.container?.version || upd?.installed_version || m.version;
            const availVer = upd ? upd.available_version : undefined;
            const compat = upd?.compatibility && upd.compatibility !== 'ok' ? upd.compatibility : m.core_compatibility;
            const compatMsg = upd?.compatibility_message || m.core_compatibility_message;
            const blockedByCore = Boolean(upd?.blocked_by_core || compat === 'core_too_low');
            const forceRequired = Boolean(upd?.force_update_required || compat === 'core_too_high');
            const image = imageRef(m.container?.image);
            const pending = (label: string) => working === m.id + ':' + label;
            return (
              <article key={m.id} className="card moduleRow">
                <span className="ico" style={tone(hue(i))}>
                  <ModuleIcon name={iconOf(m, nav)} />
                </span>
                <div className="grow">
                  <div className="row wrap title">
                    <h3>{m.name}</h3>
                    <span className="tag" title={m.container ? 'Installed container version' : 'Module version'}>
                      v{installedVer}
                    </span>
                    <Badge tone={state.tone}>
                      <i className="dot" />
                      {state.label}
                    </Badge>
                    {forceRequired && (
                      <Badge tone="warning" title={compatMsg}>
                        Force update required
                      </Badge>
                    )}
                    {blockedByCore && (
                      <Badge tone="danger" title={compatMsg}>
                        Needs newer Core
                      </Badge>
                    )}
                    {!forceRequired && !blockedByCore && upd?.update_available && (
                      <Badge tone="info">{updateBadgeLabel(installedVer, availVer)}</Badge>
                    )}
                    {!forceRequired && !blockedByCore && upd && !upd.update_available && !upd.error && (
                      <Badge tone="positive">Up to date</Badge>
                    )}
                    {upd?.error && (
                      <Badge tone="warning" title={upd.error}>
                        Check failed
                      </Badge>
                    )}
                  </div>
                  <small>
                    <code>{m.id}</code>
                    {' · '}
                    {m.container ? m.container.status || m.container.state : isContainer(m) ? 'No container' : 'External service'}
                    {memory(m) ? ' · ' + memory(m) + ' MB limit' : ''}
                    {m.manifest.dependencies?.core_version ? ' · Core ' + m.manifest.dependencies.core_version : ''}
                  </small>
                  {compatMsg && (
                    <small style={{ color: blockedByCore ? 'var(--danger)' : 'var(--warning)', display: 'block', marginTop: '4px' }}>
                      {compatMsg}
                    </small>
                  )}
                  {image && (
                    <small className="imageRef" title={'Running image: ' + m.container!.image}>
                      <Package />
                      <code>
                        {image.name && image.name + ':'}
                        <b>{image.tag}</b>
                      </code>
                    </small>
                  )}
                </div>
                {managed ? (
                  <div className="moduleActions">
                    {target ? (
                      <button className="act-ghost sm" onClick={() => navigate({ page: 'module', ...target })}>
                        <ArrowUpRight />
                        Open
                      </button>
                    ) : (
                      <span className="slot-empty" aria-hidden="true" />
                    )}
                    {m.status === 'pending_approval' ? (
                      <button className="act-primary sm" onClick={() => setOpen({ kind: 'review', module: m })}>
                        <ShieldCheck />
                        Review
                      </button>
                    ) : (
                      <button className="act-ghost sm" onClick={() => setOpen({ kind: 'review', module: m })}>
                        <KeyRound />
                        Permissions
                      </button>
                    )}
                    {m.status !== 'pending_approval' ? (
                      <button className="act-ghost sm" disabled={busy} onClick={() => setOpen({ kind: 'config', module: m })}>
                        <SlidersHorizontal />
                        Configure
                      </button>
                    ) : (
                      <span className="slot-empty" aria-hidden="true" />
                    )}
                    <button className="act-ghost sm" onClick={() => setOpen({ kind: 'logs', module: m })}>
                      <ScrollText />
                      Logs
                    </button>
                    {running ? (
                      <button className="act-secondary sm" disabled={busy} onClick={() => act(m, 'restart', () => api.restartModule(m.id))}>
                        <RotateCw />
                        {pending('restart') ? 'Restarting…' : 'Restart'}
                      </button>
                    ) : (
                      <span className="slot-empty" aria-hidden="true" />
                    )}
                    <button
                      className={forceRequired || (upd?.update_available && !blockedByCore) ? 'act-primary sm' : 'act-secondary sm'}
                      disabled={busy || blockedByCore}
                      title={blockedByCore ? compatMsg : undefined}
                      onClick={() => act(m, 'update', () => api.updateModule(m.id))}
                    >
                      <RefreshCw />
                      {pending('update') ? 'Updating…' : forceRequired ? 'Force update' : 'Update'}
                    </button>
                    {running ? (
                      <button className="act-secondary sm" disabled={busy} onClick={() => act(m, 'stop', () => api.stopModule(m.id))}>
                        <Square />
                        {pending('stop') ? 'Stopping…' : 'Stop'}
                      </button>
                    ) : (
                      <button className="act-positive sm" disabled={busy} onClick={() => act(m, 'start', () => api.startModule(m.id))}>
                        <Play />
                        {pending('start') ? 'Starting…' : 'Start'}
                      </button>
                    )}
                    <button
                      className="iconBtn danger"
                      disabled={busy}
                      aria-label={'Remove ' + m.name}
                      title={'Remove ' + m.name}
                      onClick={() => setOpen({ kind: 'remove', module: m })}
                    >
                      <Trash2 />
                    </button>
                  </div>
                ) : (
                  <div className="tools actions end">
                    {target && (
                      <button className="act-ghost sm" onClick={() => navigate({ page: 'module', ...target })}>
                        <ArrowUpRight />
                        Open
                      </button>
                    )}
                    {m.status === 'pending_approval' || installable(m, dockerAvailable) ? (
                      <button className="act-primary sm" onClick={() => setOpen({ kind: 'review', module: m })}>
                        {installable(m, dockerAvailable) ? <Download /> : <ShieldCheck />}
                        {installable(m, dockerAvailable) ? 'Review & install' : 'Review permissions'}
                      </button>
                    ) : (
                      <button className="act-ghost sm" onClick={() => setOpen({ kind: 'review', module: m })}>
                        <KeyRound />
                        Permissions
                      </button>
                    )}
                  </div>
                )}
              </article>
            );
          })}
        </div>
      </section>

      <section aria-labelledby="store-heading">
        <div className="sectionHead">
          <h2 id="store-heading">Store catalog</h2>
          <span className="count">{catalog.length}</span>
        </div>
        {!catalog.length && (
          <div className="card quiet tall">
            <ShieldCheck />
            <span>
              {installed.length ? 'Every module from the catalog is installed.' : 'The catalog is empty. Register a custom module to get started.'}
            </span>
          </div>
        )}
        <div className="store">
          {catalog.map((m, i) => {
            const api_scopes = m.manifest.permissions.api?.length ?? 0;
            const secrets = m.manifest.permissions.secrets?.length ?? 0;
            const coreBlocked = m.core_compatibility === 'core_too_low';
            const blocked = (isContainer(m) && !dockerAvailable) || coreBlocked;
            return (
              <article key={m.id} className="card storeCard">
                <header>
                  <span className="ico" style={tone(hue(installed.length + i))}>
                    <ModuleIcon name={iconOf(m, nav)} />
                  </span>
                  <div className="grow">
                    <h3 className="clip">{m.name}</h3>
                    <small className="clip">
                      v{m.version} · <code>{m.id}</code>
                      {m.manifest.dependencies?.core_version ? ` · Core ${m.manifest.dependencies.core_version}` : ''}
                    </small>
                  </div>
                </header>
                <p className="clamp">{m.description || 'No description provided.'}</p>
                {coreBlocked && m.core_compatibility_message && (
                  <small style={{ color: 'var(--danger)' }}>{m.core_compatibility_message}</small>
                )}
                <ul className="facts">
                  <li>
                    <KeyRound />
                    {api_scopes} API {api_scopes === 1 ? 'scope' : 'scopes'}
                    {secrets ? ' · ' + secrets + (secrets === 1 ? ' secret' : ' secrets') : ''}
                  </li>
                  <li>
                    <Network />
                    <span className="clip">{egressSummary(m)}</span>
                  </li>
                </ul>
                <footer>
                  <small>
                    {coreBlocked
                      ? 'Needs newer Core'
                      : isContainer(m) && !dockerAvailable
                        ? 'Needs the Docker engine'
                        : memory(m)
                          ? memory(m) + ' MB memory limit'
                          : ''}
                  </small>
                  <button
                    className="act-primary sm"
                    disabled={blocked}
                    title={coreBlocked ? m.core_compatibility_message : undefined}
                    onClick={() => setOpen({ kind: 'review', module: m })}
                  >
                    <Download />
                    Install
                  </button>
                </footer>
              </article>
            );
          })}
        </div>
      </section>

      {open?.kind === 'review' && (
        <ReviewSheet m={open.module} dockerAvailable={dockerAvailable} close={close} refresh={refresh} />
      )}
      {open?.kind === 'remove' && <RemoveSheet m={open.module} close={close} refresh={refresh} />}
      {open?.kind === 'config' && <ConfigSheet m={open.module} close={close} refresh={refresh} />}
      {open?.kind === 'logs' && <LogsSheet m={open.module} close={close} />}
      {open?.kind === 'register' && <RegisterSheet close={close} refresh={refresh} />}
    </>
  );
}

/** What a module is allowed to do, with anything it newly asks for marked. */
function Permissions({ m }: { m: ModuleRecord }) {
  const p = m.manifest.permissions;
  const added = m.pending_permissions;
  const egress = p.network?.egress ?? [];
  const rows: [label: string, values: string[], fresh: string[]][] = [
    ['API', p.api ?? [], added?.added_api ?? []],
    ['Subscribes to', p.events?.subscribe ?? [], added?.added_subscribe ?? []],
    ['Publishes', p.events?.publish ?? [], added?.added_publish ?? []],
    ['Secrets', p.secrets ?? [], added?.added_secrets ?? []],
  ];
  return (
    <dl className="perms">
      {rows.map(([label, values, fresh]) => (
        <div key={label}>
          <dt>{label}</dt>
          <dd>
            {values.length
              ? values.map((value) => (
                  <code key={value} className={fresh.includes(value) ? 'fresh' : ''}>
                    {value}
                    {fresh.includes(value) && ' · new'}
                  </code>
                ))
              : 'None'}
          </dd>
        </div>
      ))}
      <div>
        <dt>Network</dt>
        <dd>
          {egress.length
            ? egress.map((rule) => {
                const fresh = added?.added_egress?.some((a) => a.description === rule.description);
                return (
                  <span key={rule.description} className={fresh ? 'fresh' : ''}>
                    {egressLabel(rule)}
                    {fresh && ' · new'}
                  </span>
                );
              })
            : egressSummary(m)}
        </dd>
      </div>
      <div>
        <dt>Runtime</dt>
        <dd>
          {isContainer(m) ? m.container?.image || m.manifest.runtime.image || 'Container' : m.endpoint || 'External service'}
          {memory(m) ? ' · ' + memory(m) + ' MB limit' : ''}
        </dd>
      </div>
    </dl>
  );
}

function ReviewSheet({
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
  const { busy, run, error } = useAction();
  const install = installable(m, dockerAvailable);
  const approve = !install && (m.status === 'pending_approval' || m.status === 'available');
  const known = installFields(m.id);
  const [image, setImage] = useState(m.manifest.runtime.image ?? '');
  const [values, setValues] = useState<Record<string, string>>({});
  const [extra, setExtra] = useState<[string, string][]>([]);
  const [invalid, setInvalid] = useState('');

  return (
    <Sheet title={m.name} subtitle={'v' + m.version + ' · ' + m.id} close={close} wide>
      {m.description && <p>{m.description}</p>}
      {m.pending_permissions && (
        <Notice tone="warning">This version asks for permissions you haven’t approved yet. They are marked “new”.</Notice>
      )}
      <h3>Permissions</h3>
      <Permissions m={m} />

      {install && (
        <>
          <h3>Container</h3>
          <div className="formGrid">
            <label className="field span">
              <span>Image</span>
              <input spellCheck={false} value={image} onChange={(e) => setImage(e.target.value)} />
            </label>
            {known?.map((field) => (
              <label key={field.env} className="field">
                <span>{field.label}</span>
                <input
                  type={field.secret ? 'password' : 'text'}
                  autoComplete="off"
                  spellCheck={false}
                  placeholder={field.placeholder}
                  value={values[field.env] ?? ''}
                  onChange={(e) => setValues({ ...values, [field.env]: e.target.value })}
                />
                <small>
                  <code>{field.env}</code>
                  {field.hint ? ' · ' + field.hint : ''}
                </small>
              </label>
            ))}
          </div>
          {!known && <EnvRows rows={extra} onChange={setExtra} />}
          {known && known.length > 0 && <small className="footnote">Leave a field empty to use Core’s default.</small>}
        </>
      )}

      <details>
        <summary>
          <FileCode />
          Inspect module.yaml
        </summary>
        <pre>{JSON.stringify(m.manifest, null, 2)}</pre>
      </details>

      {invalid && <Notice tone="danger">“{invalid}” isn’t a valid variable name. Use capitals, digits and underscores.</Notice>}
      {error}
      {!dockerAvailable && isContainer(m) && !m.container && (
        <Notice tone="info">
          Core can’t start this container because the Docker engine isn’t connected. Approving only grants the
          permissions.
        </Notice>
      )}
      <div className="sheetActions">
        <button className="act-secondary" onClick={close}>
          {install || approve ? 'Cancel' : 'Close'}
        </button>
        {approve && (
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
        {install && (
          <button
            className="act-primary"
            disabled={busy}
            onClick={() => {
              const { env, invalid: bad } = installEnv([...Object.entries(values), ...extra]);
              setInvalid(bad ?? '');
              if (bad) return;
              run(async () => {
                await api.installModule(m.id, {
                  manifest_sha256: m.manifest_sha256,
                  image: image.trim() || undefined,
                  env,
                });
                refresh();
                close();
              });
            }}
          >
            <Download />
            {busy ? 'Pulling & starting…' : 'Install & Start'}
          </button>
        )}
      </div>
    </Sheet>
  );
}

/** A name/value editor for environment variables that have no field of their own. */
function EnvRows({ rows, onChange }: { rows: [string, string][]; onChange: (rows: [string, string][]) => void }) {
  return (
    <div className="envRows">
      {rows.map(([key, value], i) => (
        <div key={i} className="row">
          <input
            aria-label="Variable name"
            placeholder="VARIABLE_NAME"
            spellCheck={false}
            value={key}
            onChange={(e) => onChange(rows.map((row, n) => (n === i ? [e.target.value.toUpperCase(), row[1]] : row)))}
          />
          <input
            aria-label="Value"
            placeholder="value"
            spellCheck={false}
            value={value}
            onChange={(e) => onChange(rows.map((row, n) => (n === i ? [row[0], e.target.value] : row)))}
          />
          <button
            type="button"
            className="iconBtn"
            aria-label="Remove variable"
            onClick={() => onChange(rows.filter((_, n) => n !== i))}
          >
            <X />
          </button>
        </div>
      ))}
      <button type="button" className="link" onClick={() => onChange([...rows, ['', '']])}>
        <Plus />
        Add environment variable
      </button>
    </div>
  );
}

/** Edits the environment an installed module's container runs with. */
function ConfigSheet({ m, close, refresh }: { m: ModuleRecord; close: () => void; refresh: () => void }) {
  const { busy, run, error } = useAction();
  const [rev, retry] = useState(0);
  const config = useResource('config:' + m.id, () => api.moduleConfig(m.id), rev);
  const [values, setValues] = useState<Record<string, string>>({});
  const [reset, setReset] = useState<string[]>([]);
  const [extra, setExtra] = useState<[string, string][]>([]);
  const cfg = config.data;
  const fields = cfg ? configFields(m.id, cfg) : [];
  const changes = configChanges(fields, values, reset, extra);
  const count = Object.keys(changes.env).length;
  const running = m.container?.state === 'running';
  const image = imageRef(cfg?.image);

  return (
    <Sheet title={'Configure ' + m.name} subtitle={m.id} close={close} wide>
      {config.error && (
        <Notice tone="danger">
          Couldn’t load this module’s configuration ({config.error}).{' '}
          <button className="link" onClick={() => retry((n) => n + 1)}>
            Retry
          </button>
        </Notice>
      )}
      {!cfg && !config.error && <p className="quiet">Reading the container’s configuration…</p>}
      {cfg && (
        <>
          <p>
            These are the environment variables this module’s container runs with. Saving recreates the container on the
            image it already runs
            {image && (
              <>
                {' '}
                (<code title={cfg.image}>{(image.name && image.name + ':') + image.tag}</code>)
              </>
            )}
            ; its data volume is kept.
          </p>
          {!fields.length && !cfg.free_form && <p className="quiet">This module has nothing to configure.</p>}
          {fields.length > 0 && (
            <div className="formGrid">
              {fields.map((field) => {
                const cleared = reset.includes(field.env);
                const named = field.label !== field.env;
                const notes = [field.secret ? (field.configured ? 'A value is stored' : 'Not set') : '', field.hint]
                  .filter(Boolean)
                  .join(' · ');
                return (
                  <div key={field.env} className="field configField">
                    <label className="field">
                      <span>
                        {field.label}
                        {field.overridden && !cleared && <em>custom</em>}
                      </span>
                      <input
                        type={field.secret ? 'password' : 'text'}
                        autoComplete={field.secret ? 'new-password' : 'off'}
                        spellCheck={false}
                        disabled={cleared}
                        placeholder={
                          cleared
                            ? cfg.free_form
                              ? 'Removed when you save'
                              : 'Core’s default applies after saving'
                            : field.secret && field.configured
                              ? 'Stored · leave blank to keep it'
                              : field.placeholder
                        }
                        value={cleared ? '' : (values[field.env] ?? field.value)}
                        onChange={(e) => setValues({ ...values, [field.env]: e.target.value })}
                      />
                    </label>
                    {(named || notes) && (
                      <small>
                        {named && <code>{field.env}</code>}
                        {named && notes && ' · '}
                        {notes}
                      </small>
                    )}
                    {field.overridden && (
                      <button
                        type="button"
                        className="link"
                        onClick={() =>
                          setReset(cleared ? reset.filter((key) => key !== field.env) : [...reset, field.env])
                        }
                      >
                        <RotateCcw />
                        {cleared ? 'Keep the current value' : cfg.free_form ? 'Remove this variable' : 'Reset to default'}
                      </button>
                    )}
                  </div>
                );
              })}
            </div>
          )}
          {cfg.free_form && <EnvRows rows={extra} onChange={setExtra} />}
          {!cfg.free_form && fields.length > 0 && (
            <small className="footnote">
              Clear a field, or reset it, to go back to Core’s default. Secrets are never shown again once saved.
            </small>
          )}
          {changes.invalid && (
            <Notice tone="danger">
              “{changes.invalid}” isn’t a valid variable name. Use capitals, digits and underscores.
            </Notice>
          )}
        </>
      )}
      {error}
      <div className="sheetActions">
        <button className="act-secondary" onClick={close}>
          Cancel
        </button>
        <button
          className="act-primary"
          disabled={busy || !cfg || !!changes.invalid || !count}
          onClick={() =>
            run(async () => {
              await api.updateModuleConfig(m.id, changes.env);
              refresh();
              close();
            })
          }
        >
          <SlidersHorizontal />
          {busy ? 'Recreating the container…' : running ? 'Save & restart' : 'Save'}
        </button>
      </div>
    </Sheet>
  );
}

const tails = ['50', '120', '500'] as const;
const clockTime = (iso: string) => new Date(iso).toLocaleTimeString(undefined, { hour12: false });

/** The tail of an installed module's container output. */
function LogsSheet({ m, close }: { m: ModuleRecord; close: () => void }) {
  const [tail, setTail] = useState<(typeof tails)[number]>('120');
  const [rev, reload] = useState(0);
  const [follow, setFollow] = useState(false);
  const logs = useResource('logs:' + m.id + ':' + tail, () => api.moduleLogs(m.id, Number(tail)), rev);
  const lines = logs.data ? logLines(logs.data.logs) : [];
  const box = useRef<HTMLPreElement>(null);
  const pinned = useRef(true);

  // New output keeps the view at the end, unless the reader scrolled up to read.
  useEffect(() => {
    const el = box.current;
    if (el && pinned.current) el.scrollTop = el.scrollHeight;
  }, [logs.data]);
  useEffect(() => {
    if (!follow) return;
    const timer = setInterval(() => reload((n) => n + 1), 4000);
    return () => clearInterval(timer);
  }, [follow]);

  return (
    <Sheet title={m.name + ' logs'} subtitle={m.container?.name || m.id} close={close} wide>
      <div className="logTools">
        <Segmented
          label="Lines to show"
          value={tail}
          onChange={(next) => {
            pinned.current = true;
            setTail(next);
          }}
          options={tails.map((value) => ({ value, label: value + ' lines' }))}
        />
        <label className="check">
          <input type="checkbox" checked={follow} onChange={(e) => setFollow(e.target.checked)} />
          <span>Auto-refresh</span>
        </label>
        <div className="tools end">
          <button className="act-secondary sm" onClick={() => reload((n) => n + 1)}>
            <RefreshCw />
            Refresh
          </button>
          <CopyButton text={logs.data?.logs ?? ''} label="Copy the log output">
            Copy
          </CopyButton>
        </div>
      </div>
      {logs.error && <Notice tone="danger">Couldn’t read the logs: {logs.error}</Notice>}
      {!logs.data && !logs.error && <p className="quiet">Reading the container’s output…</p>}
      {logs.data && !lines.length && <p className="quiet">This container hasn’t written any output yet.</p>}
      {lines.length > 0 && (
        <pre
          ref={box}
          className="logs"
          tabIndex={0}
          aria-label={'Last ' + lines.length + ' log lines of ' + m.name}
          onScroll={(e) => {
            const el = e.currentTarget;
            pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 32;
          }}
        >
          {lines.map((line, i) => (
            <span key={i}>
              {line.time && <time dateTime={line.time}>{clockTime(line.time)}</time>}
              {line.text + '\n'}
            </span>
          ))}
        </pre>
      )}
      <small className="footnote">
        Standard output and errors of the container, newest last. Timestamps are shown in your local time.
      </small>
    </Sheet>
  );
}

function RemoveSheet({ m, close, refresh }: { m: ModuleRecord; close: () => void; refresh: () => void }) {
  const { busy, run, error } = useAction();
  const [purge, setPurge] = useState(false);
  return (
    <Sheet title={'Remove ' + m.name + '?'} subtitle={m.id} close={close}>
      <p>
        Core stops and removes this module’s container. Its pages, widget and settings disappear from HomeCore until
        you install it again.
      </p>
      <label className="check">
        <input type="checkbox" checked={purge} onChange={(e) => setPurge(e.target.checked)} />
        <span>
          <b>Also delete this module’s data</b>
          <small>This can’t be undone. Leave it off to keep the data for a later reinstall.</small>
        </span>
      </label>
      {error}
      <div className="sheetActions">
        <button className="act-secondary" onClick={close}>
          Cancel
        </button>
        <button
          className="act-danger-destructive"
          disabled={busy}
          onClick={() =>
            run(async () => {
              await api.uninstallModule(m.id, purge);
              refresh();
              close();
            })
          }
        >
          <Trash2 />
          {busy ? 'Removing…' : purge ? 'Remove and delete data' : 'Remove module'}
        </button>
      </div>
    </Sheet>
  );
}

function RegisterSheet({ close, refresh }: { close: () => void; refresh: () => void }) {
  const { busy, run, error } = useAction();
  const [yaml, setYaml] = useState('');
  const [endpoint, setEndpoint] = useState('');
  return (
    <Sheet title="Register custom module" subtitle="Bring a community module or one you built" close={close} wide>
      <p>
        Paste the module’s <code>module.yaml</code>. It joins the list as “Needs approval”, and nothing runs until you
        review its permissions.
      </p>
      <label className="field">
        <span>module.yaml</span>
        <textarea
          rows={11}
          spellCheck={false}
          placeholder={'id: community.example\nname: Example\nversion: 0.1.0\nruntime:\n  type: container\n  image: ghcr.io/you/example:latest\n  port: 8090\npermissions:\n  api: []'}
          value={yaml}
          onChange={(e) => setYaml(e.target.value)}
        />
      </label>
      <label className="field">
        <span>Endpoint override</span>
        <input placeholder="http://example:8090" spellCheck={false} value={endpoint} onChange={(e) => setEndpoint(e.target.value)} />
        <small>Optional. Only for modules that already run outside Core’s Docker network.</small>
      </label>
      {error}
      <div className="sheetActions">
        <button className="act-secondary" onClick={close}>
          Cancel
        </button>
        <button
          className="act-primary"
          disabled={busy || !yaml.trim()}
          onClick={() =>
            run(async () => {
              await api.registerModule(yaml, endpoint.trim() || undefined);
              refresh();
              close();
            })
          }
        >
          <Plus />
          Register module
        </button>
      </div>
    </Sheet>
  );
}
