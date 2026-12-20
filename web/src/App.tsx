import { useEffect, useLayoutEffect, useState } from 'react';
import { CalendarDays, Home, House, Mail, Search, Sun, Moon, LogOut, Palette, Menu } from 'lucide-react';
import { api, type AuthStatus, type User, type ActiveSkin, type SearchResult } from './api';
import { applySkin, type Scheme, type SkinManifest } from './skin';
import { liveUpdates, pageFor, paths, searchTarget, type Page } from './client';
import { Hit, Queue, Sheet, useAction, useResource } from './components/shared';
import { Dashboard, Modules, Picker } from './components/Dashboard';
import { InboxView } from './components/Mail';
import { Calendar } from './components/Calendar';

export default function App() {
  const [expired, setExpired] = useState(false);
  useEffect(() => {
    const expire = () => setExpired(true);
    window.addEventListener('session-expired', expire);
    return () => window.removeEventListener('session-expired', expire);
  }, []);
  if (expired) return <Login status={{ authenticated: false, needs_setup: false }} />;
  return <Session />;
}

function Session() {
  const status = useResource('session', api.authStatus);
  if (status.error)
    return (
      <div className="pad" role="alert">
        {status.error}
        <button onClick={() => location.reload()}>Retry</button>
      </div>
    );
  if (!status.data) return <p className="pad">Connecting to HomeCore…</p>;
  return status.data.authenticated && status.data.user ? (
    <Workspace user={status.data.user} />
  ) : (
    <Login status={status.data} />
  );
}

function Login({ status }: { status: AuthStatus }) {
  const { busy, run, error } = useAction();
  const setup = status.needs_setup;
  return (
    <div className="login">
      <section className="card sheet">
        <h1 className="brand row">
          <House />
          HomeCore
        </h1>
        <p>{setup ? 'Create the first administrator account.' : 'Sign in to your home server.'}</p>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const form = new FormData(e.currentTarget);
            const credentials = {
              username: String(form.get('username')),
              password: String(form.get('password')),
            };
            run(async () => {
              if (setup) await api.setup({ ...credentials, display_name: String(form.get('display_name')) });
              else await api.login(credentials);
              location.reload();
            });
          }}
        >
          <label>
            Username
            <input name="username" required autoComplete="username" />
          </label>
          {setup && (
            <label>
              Display name
              <input name="display_name" />
            </label>
          )}
          <label>
            Password
            <input
              name="password"
              type="password"
              required
              minLength={8}
              autoComplete={setup ? 'new-password' : 'current-password'}
            />
          </label>
          {error}
          <button className="act-primary" disabled={busy}>
            {setup ? 'Create account' : 'Sign in'}
          </button>
        </form>
      </section>
    </div>
  );
}

function GlobalSearch({ close, open }: { close: () => void; open: (hit: SearchResult) => void }) {
  const [query, set] = useState('');
  const q = query.trim();
  const { data, error } = useResource(
    q,
    (signal) => (q ? api.search(q, signal) : Promise.resolve({ results: [] })),
    0,
    180,
  );
  return (
    <Sheet title="Search HomeCore" close={close}>
      <div className="search">
        <Search />
        <input
          autoFocus
          aria-label="Global search"
          placeholder="Search mail, events and modules…"
          value={query}
          onChange={(e) => set(e.target.value)}
        />
      </div>
      <div id="results">
        {error && <p role="alert">{error}</p>}
        {q && !error && !data && <p>Searching…</p>}
        {q && data && !data.results.length && <p>No results.</p>}
        {data?.results.map((r) => (
          <button key={r.module_id + r.item_id} onClick={() => open(r)}>
            <span>
              <small>
                {r.module_id} · {r.subtitle}
              </small>
              <b className="clip">
                <Hit text={r.title} q={q} />
              </b>
              <small className="clip">
                <Hit text={r.snippet} q={q} />
              </small>
            </span>
          </button>
        ))}
      </div>
    </Sheet>
  );
}

const pages = { Core: Home, Mail, Calendar: CalendarDays };
function readTarget() {
  const params = new URLSearchParams(location.search);
  const id = params.get(location.pathname === '/calendar' ? 'event' : 'message');
  return id && /^[\w-]{1,128}$/.test(id) ? { id, date: params.get('date') ?? undefined } : undefined;
}

function Workspace({ user }: { user: User }) {
  const [page, setPage] = useState(() => pageFor(window.location.pathname));
  const [target, setTarget] = useState<{ id: string; date?: string } | undefined>(readTarget);
  const [popup, setPopup] = useState<'search' | 'skins' | 'menu'>();
  const [rev, bump] = useState({ mail: 0, approvals: 0, manifest: 0, calendar: 0, network: 0 });
  const refresh = () =>
    bump((r) => ({
      mail: r.mail + 1,
      approvals: r.approvals + 1,
      manifest: r.manifest + 1,
      calendar: r.calendar + 1,
      network: r.network + 1,
    }));
  const [live, setLive] = useState(false);
  const [skinError, setSkinError] = useState(false);
  const manifest = useResource('manifest', api.uiManifest, rev.manifest);
  const [skinRevision, retrySkins] = useState(0);
  const skins = useResource('skins', api.skins, skinRevision);
  const approvals = useResource('approvals', api.listApprovals, rev.approvals);
  const accounts = useResource('accounts', api.mail.listAccounts, rev.mail);
  const [active, setActive] = useState<ActiveSkin>();
  const { run, busy, error } = useAction();
  useEffect(() => {
    let stopped = false,
      timer: number;
    let backoff = 1000;
    const updates = liveUpdates((domain) => bump((r) => ({ ...r, [domain]: r[domain] + 1 })));
    const pop = () => {
      setPage(pageFor(location.pathname));
      setTarget(readTarget());
      setPopup(undefined);
    };
    window.addEventListener('popstate', pop);
    function connect() {
      const ws = new WebSocket(
        (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/ws',
      );
      ws.onopen = () => {
        if (stopped) return;
        backoff = 1000;
        setLive(true);
      };
      ws.onmessage = (e) => updates.receive(e.data);
      ws.onclose = () => {
        if (!stopped) {
          setLive(false);
          timer = window.setTimeout(connect, backoff + Math.random() * 500);
          backoff = Math.min(30000, backoff * 2);
        }
      };
      socket = ws;
    }
    let socket: WebSocket;
    connect();
    const key = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (!document.querySelector('dialog[open]')) setPopup('search');
      }
    };
    window.addEventListener('keydown', key);
    window.addEventListener('focus', refresh);
    const poll = setInterval(refresh, 60000);
    return () => {
      stopped = true;
      clearTimeout(timer);
      clearInterval(poll);
      socket.onmessage = null;
      socket.close();
      updates.dispose();
      window.removeEventListener('popstate', pop);
      window.removeEventListener('focus', refresh);
      window.removeEventListener('keydown', key);
    };
  }, []);
  useLayoutEffect(() => {
    if (manifest.data) setActive(manifest.data);
  }, [manifest.data]);
  useLayoutEffect(() => {
    if (!active) return;
    try {
      applySkin(active.active_skin, active.active_scheme);
      setSkinError(false);
    } catch {
      setSkinError(true);
    }
  }, [active]);
  function go(p: Page, result?: { id: string; date?: string }) {
    const url = new URL(paths[p], location.origin);
    if (result && (p === 'Mail' || p === 'Calendar')) {
      url.searchParams.set(p === 'Mail' ? 'message' : 'event', result.id);
      if (p === 'Calendar' && result.date) url.searchParams.set('date', result.date);
    }
    if (url.href !== location.href) history.pushState(null, '', url.href);
    setTarget(result);
    setPage(p);
    setPopup(undefined);
  }
  if (!active)
    return (
      <p className="pad">
        {manifest.error || 'Loading your workspace…'}
        {manifest.error && <button onClick={refresh}>Retry</button>}
      </p>
    );
  const { active_skin: skin, active_scheme: scheme } = active;
  const choose = (s: SkinManifest, mode: Scheme) =>
    run(async () => {
      setActive(await api.activate(s.id, mode));
      refresh();
    });
  const picker = <Picker skins={skins.data?.skins ?? [skin]} active={active} choose={choose} busy={busy} />;
  const nav = (Object.keys(pages) as (keyof typeof pages)[]).map((p) => {
    const Icon = pages[p];
    return (
      <button
        key={p}
        title={p}
        aria-label={p}
        aria-current={page === p ? 'page' : undefined}
        className={page === p ? 'active' : ''}
        onClick={() => go(p)}
      >
        <Icon />
        <span>{p}</span>
      </button>
    );
  });
  const close = () => setPopup(undefined);
  const items = approvals.data?.approvals ?? [];
  return (
    <div id="shell">
      <header>
        <button className="drawerToggle" aria-label="Menu" onClick={() => setPopup('menu')}>
          <Menu />
        </button>
        <div className="brand row">
          <House />
          HomeCore
        </div>
        <nav>{nav}</nav>
        <div className="tools end">
          <button
            className="find act-secondary"
            aria-label="Search HomeCore"
            onClick={() => setPopup('search')}
          >
            <Search />
            <span>Search HomeCore</span>
            <kbd className="end">Ctrl K</kbd>
          </button>
          <button title="Skins" aria-label="Skins" onClick={() => setPopup('skins')}>
            <Palette />
          </button>
          <button
            disabled={busy || !skin?.schemes?.light}
            title={skin?.schemes?.light ? 'Switch color scheme' : 'This skin only supports dark mode'}
            aria-label="Switch color scheme"
            onClick={() => choose(skin, scheme === 'light' ? 'dark' : 'light')}
          >
            {scheme === 'light' ? <Moon /> : <Sun />}
          </button>
          <span className={'dot ' + (live ? '' : 'amber')} title={live ? 'Live updates' : 'Reconnecting'} />
          <span className="avatar" title={user.display_name}>
            {user.display_name.slice(0, 1).toUpperCase()}
          </span>
          <button
            title="Sign out"
            aria-label="Sign out"
            onClick={() =>
              run(async () => {
                await api.logout();
                location.reload();
              })
            }
          >
            <LogOut />
          </button>
        </div>
      </header>
      <main className="stack" key={page}>
        {error}
        {skinError && <p role="alert">Couldn’t apply this skin. Choose another in Appearance.</p>}
        {(manifest.error || approvals.error || skins.error) && (
          <div className="error" role="alert">
            Core refresh failed.{' '}
            <button
              onClick={() => {
                if (skins.error) retrySkins((n) => n + 1);
                refresh();
              }}
            >
              Retry
            </button>
          </div>
        )}
        {page === 'Approvals' && (
          <div className="scroll">
            <Queue items={items} refresh={refresh} />
          </div>
        )}
        {page === 'Modules' && (
          <div className="scroll">
            <Modules
              modules={manifest.data?.modules ?? []}
              dockerAvailable={manifest.data?.docker_available}
              dockerError={manifest.data?.docker_error}
              refresh={refresh}
            />
          </div>
        )}
        {page === 'Core' && (
          <Dashboard
            user={user}
            modules={manifest.data?.modules ?? []}
            dockerAvailable={manifest.data?.docker_available}
            dockerError={manifest.data?.docker_error}
            items={items}
            accounts={accounts.data?.accounts}
            picker={picker}
            go={go}
            rev={rev.network}
            calendarRev={rev.calendar}
            refresh={refresh}
          />
        )}
        {page === 'Mail' && (
          <InboxView
            key={target?.id}
            initial={target?.id}
            accounts={accounts.data?.accounts ?? []}
            accountsError={accounts.error}
            refresh={() => bump((r) => ({ ...r, mail: r.mail + 1 }))}
            rev={rev.mail}
          />
        )}
        {page === 'Calendar' && (
          <Calendar
            key={target?.id}
            initial={target?.date}
            eventId={target?.id}
            items={items}
            refresh={refresh}
            rev={rev.calendar}
          />
        )}
      </main>
      {popup === 'search' && (
        <GlobalSearch
          close={close}
          open={(hit) => {
            const result = searchTarget(hit);
            go(result.page, result);
          }}
        />
      )}
      {popup === 'skins' && (
        <Sheet title="Appearance" close={close}>
          {picker}
          {error}
        </Sheet>
      )}
      {popup === 'menu' && (
        <Sheet title="Navigation" close={close}>
          {nav}
        </Sheet>
      )}
    </div>
  );
}
