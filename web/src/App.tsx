import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Fingerprint, Home, House, KeyRound, LogOut, Menu, Moon, Search, Settings, Sun } from 'lucide-react';
import { api, type ActiveSkin, type AuthStatus, type NavEntry, type SearchResult, type User } from './api';
import { applySkin, preferredScheme, rememberScheme, type Scheme, type SkinManifest } from './skin';
import { frameable, hrefFor, liveUpdates, routeFor, searchTarget, type Route } from './client';
import { createPasskey, getPasskey, passkeysSupported } from './webauthn';
import { Hit, ModuleIcon, Notice, Queue, Segmented, Sheet, useAction, useResource } from './components/shared';
import { HomeDashboard } from './components/HomeDashboard';
import { Landscape } from './components/Landscape';
import { ModuleFrame } from './components/ModuleFrame';
import { AssistantDrawer } from './components/AssistantDrawer';
import { SettingsPage } from './components/SettingsPage';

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
      <div className="boot" role="alert">
        <House />
        <p>HomeCore isn’t reachable ({status.error}).</p>
        <button className="act-primary" onClick={() => location.reload()}>
          Retry
        </button>
      </div>
    );
  if (!status.data)
    return (
      <div className="boot">
        <House />
        <p>Connecting to HomeCore…</p>
      </div>
    );
  return status.data.authenticated && status.data.user ? (
    <Workspace user={status.data.user} />
  ) : (
    <Login status={status.data} />
  );
}

// --- Sign in, first-run setup and passkey recovery -------------------------

type AuthMode = 'passkey' | 'password';

function AuthCard({ title, lede, children }: { title: string; lede: string; children: ReactNode }) {
  // No skin is known before sign-in, so follow the scheme this browser last used.
  useLayoutEffect(() => {
    const root = document.documentElement;
    if (!root.dataset.scheme) root.classList.toggle('light', preferredScheme() === 'light');
  }, []);
  return (
    <div className="login">
      <section className="card authCard">
        <div className="authArt">
          <Landscape />
          <div className="brand row">
            <House />
            HomeCore
          </div>
        </div>
        <div className="authBody">
          <h1>{title}</h1>
          <p className="lede">{lede}</p>
          {children}
        </div>
      </section>
    </div>
  );
}

function ModeToggle({ mode, setMode, canPasskey }: { mode: AuthMode; setMode: (mode: AuthMode) => void; canPasskey: boolean }) {
  return (
    <Segmented
      label="Sign-in method"
      value={mode}
      onChange={setMode}
      options={[
        {
          value: 'passkey',
          label: 'Passkey',
          icon: <Fingerprint />,
          disabled: !canPasskey,
          title: canPasskey ? undefined : 'Passkeys need HTTPS or localhost',
        },
        { value: 'password', label: 'Username & Password', icon: <KeyRound /> },
      ]}
    />
  );
}

function RecoveryCard({ token }: { token: string }) {
  const { busy, run, error } = useAction();
  const [label, setLabel] = useState('Recovered Passkey');
  const [clearExisting, setClearExisting] = useState(true);
  const supported = passkeysSupported();
  return (
    <AuthCard
      title="Recover your account"
      lede="Register a new passkey to get back in. This recovery link works once and expires after 15 minutes."
    >
      <label className="field">
        <span>Name for the new passkey</span>
        <input value={label} maxLength={80} onChange={(e) => setLabel(e.target.value)} />
      </label>
      <label className="check">
        <input type="checkbox" checked={clearExisting} onChange={(e) => setClearExisting(e.target.checked)} />
        <span>
          <b>Remove my old passkeys</b>
          <small>Recommended if a device was lost or stolen.</small>
        </span>
      </label>
      {error}
      {!supported && (
        <Notice tone="warning">Passkeys need a secure connection. Open this link over HTTPS, e.g. your reverse-proxy domain.</Notice>
      )}
      <button
        className="act-primary block"
        disabled={busy || !supported}
        onClick={() =>
          run(async () => {
            const start = await api.recoveryBegin(token);
            const credential = await createPasskey(start.options);
            await api.recoveryFinish({
              token,
              challenge_id: start.challenge_id,
              name: label.trim() || 'Recovered Passkey',
              clear_existing: clearExisting,
              credential,
            });
            history.replaceState(null, '', '/');
            location.reload();
          })
        }
      >
        <Fingerprint />
        {busy ? 'Waiting for passkey…' : 'Register new passkey'}
      </button>
    </AuthCard>
  );
}

function Login({ status }: { status: AuthStatus }) {
  const recoveryToken = new URLSearchParams(location.search).get('recovery')?.trim() ?? '';
  return recoveryToken ? <RecoveryCard token={recoveryToken} /> : status.needs_setup ? <Setup /> : <SignIn status={status} />;
}

function Setup() {
  const { busy, run, error } = useAction();
  const canPasskey = passkeysSupported();
  const [mode, setMode] = useState<AuthMode>(canPasskey ? 'passkey' : 'password');
  const [displayName, setDisplayName] = useState('');
  const [passkeyLabel, setPasskeyLabel] = useState('');
  return (
    <AuthCard title="Welcome home" lede="Create the first administrator account for this HomeCore.">
      <ModeToggle mode={mode} setMode={setMode} canPasskey={canPasskey} />
      {mode === 'passkey' ? (
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              const start = await api.passkeySetupBegin(displayName);
              const credential = await createPasskey(start.options);
              await api.passkeySetupFinish({
                challenge_id: start.challenge_id,
                name: passkeyLabel.trim() || 'Primary Passkey',
                credential,
              });
              location.reload();
            });
          }}
        >
          <label className="field">
            <span>Your name</span>
            <input
              required
              minLength={2}
              maxLength={80}
              autoFocus
              autoComplete="name"
              placeholder="e.g. Florian"
              value={displayName}
              onChange={(e) => setDisplayName(e.target.value)}
            />
          </label>
          <label className="field">
            <span>
              Passkey name <em>optional</em>
            </span>
            <input
              maxLength={80}
              placeholder="e.g. Bitwarden, Windows Hello, Phone"
              value={passkeyLabel}
              onChange={(e) => setPasskeyLabel(e.target.value)}
            />
          </label>
          {error}
          <button className="act-primary block" disabled={busy}>
            <Fingerprint />
            {busy ? 'Waiting for passkey…' : 'Create account with passkey'}
          </button>
          <small className="footnote">No password needed. You can add family members and a backup password later.</small>
        </form>
      ) : (
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault();
            const form = new FormData(e.currentTarget);
            run(async () => {
              await api.setup({
                username: String(form.get('username')),
                display_name: String(form.get('display_name')),
                password: String(form.get('password')),
              });
              location.reload();
            });
          }}
        >
          <label className="field">
            <span>Username</span>
            <input name="username" required autoFocus autoCapitalize="none" spellCheck={false} autoComplete="username" />
          </label>
          <label className="field">
            <span>
              Display name <em>optional</em>
            </span>
            <input name="display_name" maxLength={80} autoComplete="name" />
          </label>
          <label className="field">
            <span>Password</span>
            <input name="password" type="password" required minLength={8} autoComplete="new-password" />
            <small>At least 8 characters.</small>
          </label>
          {error}
          <button className="act-primary block" disabled={busy}>
            Create account
          </button>
          {!canPasskey && <small className="footnote">Passkeys become available once HomeCore is served over HTTPS.</small>}
        </form>
      )}
    </AuthCard>
  );
}

function SignIn({ status }: { status: AuthStatus }) {
  const { busy, run, error } = useAction();
  const canPasskey = passkeysSupported();
  const [mode, setMode] = useState<AuthMode>(canPasskey && status.has_passkeys !== false ? 'passkey' : 'password');
  return (
    <AuthCard title="Welcome back" lede="Sign in to your home server.">
      <ModeToggle mode={mode} setMode={setMode} canPasskey={canPasskey} />
      {mode === 'passkey' ? (
        <div className="stack">
          {error}
          <button
            type="button"
            className="act-primary block"
            disabled={busy}
            autoFocus
            onClick={() =>
              run(async () => {
                const start = await api.passkeyLoginBegin();
                const credential = await getPasskey(start.options);
                await api.passkeyLoginFinish({
                  challenge_id: start.challenge_id,
                  device_name: 'web-passkey',
                  credential,
                });
                location.reload();
              })
            }
          >
            <Fingerprint />
            {busy ? 'Waiting for passkey…' : 'Sign in with passkey'}
          </button>
          <small className="footnote">Your device asks for your fingerprint, face, PIN or security key.</small>
        </div>
      ) : (
        <form
          className="stack"
          onSubmit={(e) => {
            e.preventDefault();
            const form = new FormData(e.currentTarget);
            run(async () => {
              await api.login({
                username: String(form.get('username')),
                password: String(form.get('password')),
              });
              location.reload();
            });
          }}
        >
          <label className="field">
            <span>Username</span>
            <input name="username" required autoFocus autoCapitalize="none" spellCheck={false} autoComplete="username" />
          </label>
          <label className="field">
            <span>Password</span>
            <input name="password" type="password" required minLength={8} autoComplete="current-password" />
          </label>
          {error}
          <button className="act-primary block" disabled={busy}>
            {busy ? 'Signing in…' : 'Sign in'}
          </button>
        </form>
      )}
    </AuthCard>
  );
}

// --- Workspace -------------------------------------------------------------

function GlobalSearch({
  close,
  open,
  nav,
}: {
  close: () => void;
  open: (hit: SearchResult) => void;
  nav: NavEntry[];
}) {
  const [query, set] = useState('');
  const q = query.trim();
  const { data, error } = useResource(
    q,
    (signal) => (q ? api.search(q, signal) : Promise.resolve({ results: [] })),
    0,
    180,
  );
  const entry = (id: string) => nav.find((n) => n.module_id === id);
  return (
    <Sheet title="Search HomeCore" close={close} wide>
      <div className="search">
        <Search />
        <input
          autoFocus
          aria-label="Global search"
          placeholder={nav.length ? 'Search across your modules…' : 'Search needs at least one module'}
          value={query}
          onChange={(e) => set(e.target.value)}
        />
      </div>
      <div className="results">
        {error && <Notice tone="danger">{error}</Notice>}
        {!q && (
          <p className="quiet">
            {nav.length
              ? 'Results come from every installed module that supports search.'
              : 'Core has nothing of its own to search. Install a module to get results here.'}
          </p>
        )}
        {q && !error && !data && <p className="quiet">Searching…</p>}
        {q && data && !data.results.length && <p className="quiet">No results for “{q}”.</p>}
        {data?.results.map((r) => (
          <button key={r.module_id + r.item_id} onClick={() => open(r)}>
            <span className="ico tone-neutral">
              <ModuleIcon name={entry(r.module_id)?.icon} />
            </span>
            <span className="grow">
              <b className="clip">
                <Hit text={r.title} q={q} />
              </b>
              <small className="clip">
                <Hit text={r.snippet} q={q} />
              </small>
              <small className="clip meta">
                {entry(r.module_id)?.label ?? r.module_id}
                {r.subtitle ? ' · ' + r.subtitle : ''}
              </small>
            </span>
          </button>
        ))}
      </div>
    </Sheet>
  );
}

const currentLocation = () => location.pathname + location.search + location.hash;

function Workspace({ user }: { user: User }) {
  const [route, setRoute] = useState<Route>(() => routeFor(currentLocation()));
  const [popup, setPopup] = useState<'search' | 'menu'>();
  const [rev, bump] = useState({ approvals: 0, manifest: 0, widgets: 0 });
  const [skinRevision, retrySkins] = useState(0);
  const skinsFailed = useRef(false);
  const refresh = () => {
    bump((r) => ({ approvals: r.approvals + 1, manifest: r.manifest + 1, widgets: r.widgets + 1 }));
    // The skin list loads once. If that load failed, every refresh tries it again.
    if (skinsFailed.current) retrySkins((n) => n + 1);
  };
  const [live, setLive] = useState(false);
  const [skinError, setSkinError] = useState(false);
  const manifest = useResource('manifest', api.uiManifest, rev.manifest);
  const skins = useResource('skins', api.skins, skinRevision);
  skinsFailed.current = !!skins.error;
  const approvals = useResource('approvals', api.listApprovals, rev.approvals);
  const widgets = useResource('widgets', api.dashboardWidgets, rev.widgets);
  const [active, setActive] = useState<ActiveSkin>();
  const applied = useRef('');
  const { run, busy, error } = useAction();

  useEffect(() => {
    let stopped = false,
      timer: number;
    let backoff = 1000;
    const updates = liveUpdates((domain) =>
      bump((r) =>
        // A module that starts or stops changes the nav and what the dashboard reports.
        domain === 'manifest'
          ? { ...r, manifest: r.manifest + 1, widgets: r.widgets + 1 }
          : { ...r, [domain]: r[domain] + 1 },
      ),
    );
    const pop = () => {
      setRoute(routeFor(currentLocation()));
      setPopup(undefined);
    };
    window.addEventListener('popstate', pop);
    function connect() {
      const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/ws');
      ws.onopen = () => {
        if (stopped) return;
        backoff = 1000;
        setLive(true);
      };
      ws.onmessage = (e) => {
        updates.receive(e.data);
        try {
          const event = JSON.parse(e.data)?.event;
          if (typeof event === 'string') {
            window.dispatchEvent(new CustomEvent('homecore:ws-event', { detail: event }));
          }
        } catch {
          /* ignore non-JSON frames */
        }
      };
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
    // Every refresh returns the skin again; only touch the page when it changed.
    const signature = JSON.stringify([active.active_skin, active.active_scheme]);
    if (signature === applied.current) return;
    try {
      applySkin(active.active_skin, active.active_scheme);
      applied.current = signature;
      rememberScheme(document.documentElement.dataset.scheme === 'light' ? 'light' : 'dark');
      setSkinError(false);
    } catch {
      setSkinError(true);
    }
  }, [active]);

  const nav = frameable(manifest.data?.nav);
  const modules = manifest.data?.modules ?? [];
  // A module may add several nav entries; the deepest one containing the page wins.
  const currentEntry =
    route.page === 'module'
      ? nav
          .filter((n) => n.module_id === route.moduleId)
          .sort((a, b) => b.path.length - a.path.length)
          .find((n, _, all) => route.path.startsWith(n.path.split(/[?#]/)[0]) || n === all[all.length - 1])
      : undefined;
  const pageTitle =
    route.page === 'home'
      ? 'Home'
      : route.page === 'approvals'
        ? 'Approvals'
        : route.page === 'settings'
          ? 'Settings'
          : (currentEntry?.label ?? modules.find((m) => m.id === route.moduleId)?.name ?? route.moduleId);
  useEffect(() => {
    document.title = pageTitle + ' · HomeCore';
  }, [pageTitle]);

  function navigate(next: Route) {
    const href = hrefFor(next);
    if (href !== currentLocation()) history.pushState(null, '', href);
    setRoute(next);
    setPopup(undefined);
  }
  const logout = () =>
    run(async () => {
      await api.logout();
      location.reload();
    });

  if (!active || !manifest.data)
    return (
      <div className="boot" role={manifest.error ? 'alert' : undefined}>
        <House />
        <p>{manifest.error ? 'Couldn’t load your workspace (' + manifest.error + ').' : 'Loading your workspace…'}</p>
        {manifest.error && (
          <button className="act-primary" onClick={refresh}>
            Retry
          </button>
        )}
      </div>
    );

  const { active_skin: skin, active_scheme: scheme } = active;
  const choose = (s: SkinManifest, mode: Scheme) =>
    run(async () => {
      setActive(await api.activate(s.id, mode));
      refresh();
    });
  const admin = user.role === 'admin';
  const pending = (approvals.data?.approvals ?? []).filter((a) => a.status === 'pending').length;
  const item = (key: string, label: string, icon: ReactNode, target: Route, current: boolean, extra?: ReactNode) => (
    <button
      key={key}
      title={label}
      aria-label={label}
      aria-current={current ? 'page' : undefined}
      className={current ? 'active' : ''}
      onClick={() => navigate(target)}
    >
      {icon}
      <span>{label}</span>
      {extra}
    </button>
  );
  const navItems = [
    item(
      'home',
      'Home',
      <Home />,
      { page: 'home' },
      route.page === 'home' || route.page === 'approvals',
      pending > 0 && <i className="dot amber" title={pending + ' pending approvals'} />,
    ),
    ...nav.map((entry) =>
      item(
        entry.path,
        entry.label,
        <ModuleIcon name={entry.icon} />,
        { page: 'module', moduleId: entry.module_id, path: entry.path },
        entry === currentEntry,
        !entry.healthy && <i className="dot amber" title="Not responding" />,
      ),
    ),
    item('settings', 'Settings', <Settings />, { page: 'settings', section: 'account' }, route.page === 'settings'),
  ];
  const close = () => setPopup(undefined);
  const refreshFailed = manifest.error || approvals.error;

  return (
    <div id="shell">
      <header>
        <button className="drawerToggle iconBtn" aria-label="Menu" onClick={() => setPopup('menu')}>
          <Menu />
        </button>
        <button className="brand" aria-label="HomeCore home" onClick={() => navigate({ page: 'home' })}>
          <House />
          <span>HomeCore</span>
        </button>
        <nav aria-label="Main">{navItems}</nav>
        <div className="tools end">
          <AssistantDrawer key={user.id} admin={admin} settings={() => navigate({ page: 'settings', section: 'assistant' })} />
          <button className="find act-secondary" aria-label="Search HomeCore" onClick={() => setPopup('search')}>
            <Search />
            <span>Search</span>
            <kbd className="end">Ctrl K</kbd>
          </button>
          <button
            className="iconBtn"
            disabled={busy || !skin?.schemes?.light}
            title={skin?.schemes?.light ? 'Switch to ' + (scheme === 'light' ? 'dark' : 'light') : 'This skin only supports dark mode'}
            aria-label="Switch color scheme"
            onClick={() => choose(skin, scheme === 'light' ? 'dark' : 'light')}
          >
            {scheme === 'light' ? <Moon /> : <Sun />}
          </button>
          <span
            className={'dot liveDot ' + (live ? '' : 'amber')}
            role="img"
            aria-label={live ? 'Live updates connected' : 'Reconnecting to live updates'}
            title={live ? 'Live updates' : 'Reconnecting…'}
          />
          <button
            className="avatar"
            title={user.display_name + ' · Account & Security'}
            aria-label="Account and security"
            onClick={() => navigate({ page: 'settings', section: 'account' })}
          >
            {user.display_name.slice(0, 1).toUpperCase()}
          </button>
          <button className="iconBtn" title="Sign out" aria-label="Sign out" disabled={busy} onClick={logout}>
            <LogOut />
          </button>
        </div>
      </header>

      <main className={route.page === 'home' || route.page === 'approvals' ? '' : 'fill'}>
        {(error || skinError || refreshFailed) && (
          <div className="banners">
            {error}
            {skinError && <Notice tone="danger">Couldn’t apply this skin. Choose another under Appearance &amp; Skins.</Notice>}
            {refreshFailed && (
              <Notice tone="warning">
                Core didn’t answer the last refresh, so this may be out of date.{' '}
                <button className="link" onClick={refresh}>
                  Retry
                </button>
              </Notice>
            )}
          </div>
        )}
        {route.page === 'home' && (
          <HomeDashboard
            user={user}
            modules={modules}
            nav={nav}
            dockerAvailable={manifest.data.docker_available}
            widgets={widgets.data?.widgets}
            widgetsError={widgets.error}
            approvals={approvals.data?.approvals ?? []}
            live={live}
            navigate={navigate}
            refresh={refresh}
          />
        )}
        {route.page === 'approvals' && (
          <div className="page narrow">
            <header className="paneHead">
              <h1>Approvals</h1>
              <p>Modules ask here before they act on your behalf. Nothing happens until you approve it.</p>
            </header>
            <Queue
              items={approvals.data?.approvals ?? []}
              refresh={refresh}
              moduleNames={Object.fromEntries(modules.map((m) => [m.id, m.name]))}
            />
          </div>
        )}
        {route.page === 'settings' && (
          <SettingsPage
            user={user}
            route={route}
            navigate={navigate}
            manifest={manifest.data}
            active={active}
            skins={skins.data?.skins}
            skinsError={skins.error}
            chooseSkin={choose}
            skinBusy={busy}
            retrySkins={() => retrySkins((n) => n + 1)}
            live={live}
            refresh={refresh}
            logout={logout}
          />
        )}
        {route.page === 'module' && (
          <ModuleFrame
            key={route.path}
            src={route.path}
            title={pageTitle}
            healthy={currentEntry?.healthy ?? modules.find((m) => m.id === route.moduleId)?.healthy ?? true}
            retry={refresh}
            manage={admin ? () => navigate({ page: 'settings', section: 'modules' }) : undefined}
          />
        )}
      </main>

      {popup === 'search' && (
        <GlobalSearch close={close} nav={nav} open={(hit) => navigate(searchTarget(hit, nav))} />
      )}
      {popup === 'menu' && (
        <Sheet title="Navigation" close={close}>
          <div className="menuList">{navItems}</div>
          {manifest.data.version && <small className="buildInfo">HomeCore v{manifest.data.version}</small>}
        </Sheet>
      )}
    </div>
  );
}
