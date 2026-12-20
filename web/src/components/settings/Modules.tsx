import { useState } from 'react';
import {
  ArrowUpRight,
  Download,
  FileCode,
  KeyRound,
  Network,
  Play,
  Plus,
  RefreshCw,
  RotateCw,
  ShieldCheck,
  Square,
  Trash2,
  X,
} from 'lucide-react';
import { api, type ModuleRecord, type ModuleUpdateStatus, type NavEntry } from '../../api';
import {
  egressLabel,
  egressSummary,
  frameable,
  installEnv,
  installFields,
  isContainer,
  modulePath,
  moduleState,
  partitionModules,
  type Route,
} from '../../client';
import { hue } from '../../skin';
import { Badge, ModuleIcon, Notice, Sheet, tone, useAction } from '../shared';

interface Props {
  modules: ModuleRecord[];
  nav: NavEntry[];
  dockerAvailable?: boolean;
  dockerError?: string;
  refresh: () => void;
  navigate: (route: Route) => void;
}

type Open = { kind: 'review' | 'remove'; module: ModuleRecord } | { kind: 'register' };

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
  const [updateNote, setUpdateNote] = useState<{ tone: 'info' | 'positive' | 'warning'; text: string }>();
  const { run, busy, error } = useAction();
  const { installed, catalog } = partitionModules(modules);
  const entries = frameable(nav);
  const close = () => setOpen(undefined);

  const managedInstalled = installed.filter((m) => !!dockerAvailable && isContainer(m) && !!m.container);
  const updatableIds = managedInstalled.filter((m) => updateMap[m.id]?.update_available).map((m) => m.id);

  const act = (m: ModuleRecord, label: string, work: () => Promise<unknown>) =>
    run(async () => {
      setWorking(m.id + ':' + label);
      try {
        await work();
        if (label === 'update') {
          setUpdateMap((prev) =>
            prev[m.id] ? { ...prev, [m.id]: { ...prev[m.id], update_available: false, error: undefined } } : prev,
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
              next[item.module_id] = { ...next[item.module_id], update_available: false, error: undefined };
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
              <button className="act-secondary" disabled={busy} onClick={checkAllUpdates}>
                <RefreshCw />
                {working === 'all:check' ? 'Checking…' : 'Check for updates'}
              </button>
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
            const pending = (label: string) => working === m.id + ':' + label;
            return (
              <article key={m.id} className="card moduleRow">
                <span className="ico" style={tone(hue(i))}>
                  <ModuleIcon name={iconOf(m, nav)} />
                </span>
                <div className="grow">
                  <div className="row wrap title">
                    <h3>{m.name}</h3>
                    <span className="tag">v{m.version}</span>
                    <Badge tone={state.tone}>
                      <i className="dot" />
                      {state.label}
                    </Badge>
                    {upd?.update_available && <Badge tone="info">Update available</Badge>}
                    {upd && !upd.update_available && !upd.error && <Badge tone="positive">Up to date</Badge>}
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
                  </small>
                </div>
                <div className="tools actions">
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
                  {managed && running && (
                    <button className="act-secondary sm" disabled={busy} onClick={() => act(m, 'restart', () => api.restartModule(m.id))}>
                      <RotateCw />
                      {pending('restart') ? 'Restarting…' : 'Restart'}
                    </button>
                  )}
                  {managed && (
                    <button
                      className={upd?.update_available ? 'act-primary sm' : 'act-secondary sm'}
                      disabled={busy}
                      onClick={() => act(m, 'update', () => api.updateModule(m.id))}
                    >
                      <RefreshCw />
                      {pending('update') ? 'Updating…' : 'Update'}
                    </button>
                  )}
                  {managed && running && (
                    <button className="act-secondary sm" disabled={busy} onClick={() => act(m, 'stop', () => api.stopModule(m.id))}>
                      <Square />
                      {pending('stop') ? 'Stopping…' : 'Stop'}
                    </button>
                  )}
                  {managed && !running && (
                    <button className="act-positive sm" disabled={busy} onClick={() => act(m, 'start', () => api.startModule(m.id))}>
                      <Play />
                      {pending('start') ? 'Starting…' : 'Start'}
                    </button>
                  )}
                  {managed && (
                    <button
                      className="iconBtn danger"
                      disabled={busy}
                      aria-label={'Remove ' + m.name}
                      title={'Remove ' + m.name}
                      onClick={() => setOpen({ kind: 'remove', module: m })}
                    >
                      <Trash2 />
                    </button>
                  )}
                </div>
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
            const blocked = isContainer(m) && !dockerAvailable;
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
                    </small>
                  </div>
                </header>
                <p className="clamp">{m.description || 'No description provided.'}</p>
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
                  <small>{blocked ? 'Needs the Docker engine' : memory(m) ? memory(m) + ' MB memory limit' : ''}</small>
                  <button className="act-primary sm" disabled={blocked} onClick={() => setOpen({ kind: 'review', module: m })}>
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
          {!known && (
            <div className="envRows">
              {extra.map(([key, value], i) => (
                <div key={i} className="row">
                  <input
                    aria-label="Variable name"
                    placeholder="VARIABLE_NAME"
                    spellCheck={false}
                    value={key}
                    onChange={(e) => setExtra(extra.map((row, n) => (n === i ? [e.target.value.toUpperCase(), row[1]] : row)))}
                  />
                  <input
                    aria-label="Value"
                    placeholder="value"
                    spellCheck={false}
                    value={value}
                    onChange={(e) => setExtra(extra.map((row, n) => (n === i ? [row[0], e.target.value] : row)))}
                  />
                  <button
                    type="button"
                    className="iconBtn"
                    aria-label="Remove variable"
                    onClick={() => setExtra(extra.filter((_, n) => n !== i))}
                  >
                    <X />
                  </button>
                </div>
              ))}
              <button type="button" className="link" onClick={() => setExtra([...extra, ['', '']])}>
                <Plus />
                Add environment variable
              </button>
            </div>
          )}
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
