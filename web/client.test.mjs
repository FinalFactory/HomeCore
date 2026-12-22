import test from 'node:test';
import assert from 'node:assert/strict';
import { api } from './src/api.ts';
import {
  canDeletePasskey,
  canRemovePassword,
  clock,
  configChanges,
  configFields,
  defaultCoreContainer,
  deviceKind,
  egressSummary,
  formatUptime,
  frameable,
  greeting,
  hrefFor,
  imageRef,
  installEnv,
  installFields,
  liveUpdates,
  logLines,
  modulePath,
  moduleState,
  partitionModules,
  payloadFields,
  recoveryCommands,
  relativeTime,
  routeFor,
  sameRoute,
  searchTarget,
  secondsLeft,
  updateBadgeLabel,
  validContainerName,
} from './src/client.ts';
import { encodeQr, maxQrVersion, qrCapacity, qrPath, qrQuietZone } from './src/qr.ts';
import { controlBorder, skinMessage } from './src/skin.ts';

const home = { page: 'home' };
const mailNav = { module_id: 'core.mail', label: 'Mail', icon: 'mail', path: '/m/core.mail/ui/', mobile_mode: 'tab', healthy: true };
const calendarNav = { ...mailNav, module_id: 'core.calendar', label: 'Calendar', path: '/m/core.calendar/ui/?view=month' };

/** Records every request the API client makes and answers with `body`. */
function recordFetch(body = {}) {
  const calls = [];
  global.fetch = async (path, init = {}) => {
    calls.push({ path, method: init.method ?? 'GET', body: init.body ? JSON.parse(init.body) : undefined });
    return Response.json(body);
  };
  return calls;
}

const record = (overrides = {}) => ({
  id: 'core.mail',
  name: 'Mail',
  version: '1.0.0',
  description: '',
  status: 'active',
  endpoint: 'http://mail:8080',
  healthy: true,
  manifest: { runtime: { type: 'container' }, permissions: {} },
  ...overrides,
});

// --- Routing ---------------------------------------------------------------

test('Core pages map to their routes and back to the same address', () => {
  const pages = {
    '/': home,
    '/approvals': { page: 'approvals' },
    '/settings/account': { page: 'settings', section: 'account' },
    '/settings/appearance': { page: 'settings', section: 'appearance' },
    '/settings/users': { page: 'settings', section: 'users' },
    '/settings/modules': { page: 'settings', section: 'modules' },
    '/settings/system': { page: 'settings', section: 'system' },
    '/settings/m/core.mail': { page: 'settings', section: 'module', moduleId: 'core.mail' },
    '/app/core.mail/ui/': { page: 'module', moduleId: 'core.mail', path: '/m/core.mail/ui/' },
    '/app/core.mail/ui/?view=inbox#top': { page: 'module', moduleId: 'core.mail', path: '/m/core.mail/ui/?view=inbox#top' },
  };
  for (const [href, route] of Object.entries(pages)) {
    assert.deepEqual(routeFor(href), route, href);
    assert.equal(hrefFor(route), href);
  }
});

test('settings opens on the account section and legacy addresses still resolve', () => {
  const account = { page: 'settings', section: 'account' };
  for (const href of ['/settings', '/settings/', '/settings/nope', '/settings/account/extra', '/settings/m/NotAnId', '/settings/m/core.mail/x'])
    assert.deepEqual(routeFor(href), account, href);
  assert.deepEqual(routeFor('/modules'), { page: 'settings', section: 'modules' });
});

test('a module address typed as /m/… opens the module page but is rewritten to the shell address', () => {
  const route = routeFor('/m/core.mail/ui/?q=1');
  assert.deepEqual(route, { page: 'module', moduleId: 'core.mail', path: '/m/core.mail/ui/?q=1' });
  assert.equal(hrefFor(route), '/app/core.mail/ui/?q=1');
});

test('unknown, removed and malformed addresses open Home', () => {
  for (const href of ['/mail', '/calendar', '/nope', '/approvals/1', '/modules/x', '/app', '/app/', '/app/Bad_Id/ui/', '/app/../api/users', '/m/', 'http://[bad'])
    assert.deepEqual(routeFor(href), home, href);
});

test('sameRoute compares by address', () => {
  assert.ok(sameRoute(routeFor('/settings'), { page: 'settings', section: 'account' }));
  assert.ok(!sameRoute(routeFor('/app/core.mail/ui/'), routeFor('/app/core.mail/ui/?a=1')));
});

test('module paths must stay inside one module on this origin', () => {
  assert.deepEqual(modulePath('/m/core.mail/ui/?view=settings'), { moduleId: 'core.mail', path: '/m/core.mail/ui/?view=settings' });
  assert.deepEqual(modulePath('/m/core.mail/ui/', 'core.mail'), { moduleId: 'core.mail', path: '/m/core.mail/ui/' });
  const rejected = [
    undefined,
    42,
    '',
    'https://evil.test/m/core.mail/ui/',
    '//evil.test/m/core.mail/ui/',
    'javascript:alert(1)',
    '/api/users',
    '/m/',
    '/m//evil.test/',
    '/m/Core.Mail/ui/',
    '/m/mail/ui/',
    '/m/core.mail\\..\\..\\api',
    '/m/../api/auth/logout',
    '/m/core.mail/../../api/auth/logout',
    '/m/core.mail/%2e%2e/%2e%2e/api/users',
  ];
  for (const raw of rejected) assert.equal(modulePath(raw), undefined, String(raw));
  // A path that climbs into another module is that module's path, so an owner check catches it.
  assert.equal(modulePath('/m/core.mail/../core.calendar/ui/', 'core.mail'), undefined);
  assert.equal(modulePath('/m/core.calendar/ui/', 'core.mail'), undefined);
});

test('only entries that point into their own module are framed', () => {
  const entries = [
    mailNav,
    { ...mailNav, module_id: 'core.llm-sorter', path: '/m/core.mail/ui/' },
    { ...mailNav, module_id: 'x.y', path: 'https://evil.test/' },
    calendarNav,
  ];
  assert.deepEqual(frameable(entries), [mailNav, calendarNav]);
  assert.deepEqual(frameable(undefined), []);
});

// --- Search ----------------------------------------------------------------

test('a search hit with a module URL is framed as-is, but only inside its own module', () => {
  const hit = { module_id: 'core.mail', item_id: '7', deep_link: '/m/core.mail/ui/?msg=7' };
  assert.deepEqual(searchTarget(hit, [mailNav]), { page: 'module', moduleId: 'core.mail', path: '/m/core.mail/ui/?msg=7' });
  // Without a nav entry the URL still opens: the proxy decides whether the module answers.
  assert.equal(searchTarget(hit, []).page, 'module');
  assert.deepEqual(searchTarget({ ...hit, deep_link: '/m/core.calendar/ui/?evil=1' }, [calendarNav]), home);
});

test('homecore:// links are handed to the owning module as deep_link and item', () => {
  const hit = { module_id: 'core.calendar', item_id: 'evt-1', deep_link: 'homecore://calendar/event/evt-1' };
  const route = searchTarget(hit, [mailNav, calendarNav]);
  assert.equal(route.page, 'module');
  assert.equal(route.moduleId, 'core.calendar');
  const url = new URL(route.path, 'http://core');
  assert.equal(url.pathname, '/m/core.calendar/ui/');
  assert.equal(url.searchParams.get('view'), 'month');
  assert.equal(url.searchParams.get('deep_link'), 'homecore://calendar/event/evt-1');
  assert.equal(url.searchParams.get('item'), 'evt-1');
  // The module id wins over the link's host; the host is only a fallback.
  assert.equal(searchTarget({ ...hit, module_id: 'core.mail' }, [mailNav, calendarNav]).moduleId, 'core.mail');
  assert.equal(searchTarget({ ...hit, module_id: '' }, [mailNav, calendarNav]).moduleId, 'core.calendar');
});

test('search hits that cannot be opened safely fall back', () => {
  const hit = { module_id: 'core.mail', item_id: '1', deep_link: 'homecore://mail/msg/1' };
  assert.deepEqual(searchTarget({ ...hit, deep_link: 'homecore://approvals/abc' }, [mailNav]), { page: 'approvals' });
  assert.deepEqual(searchTarget(hit, []), home, 'module not installed');
  assert.deepEqual(searchTarget({ ...hit, module_id: 'core.notes' }, [calendarNav]), home, 'no owning entry');
  // A malformed link still opens the module, but nothing from the link is forwarded.
  const malformed = searchTarget({ ...hit, item_id: '../../x', deep_link: 'homecore://mail/msg/../1' }, [mailNav]);
  assert.deepEqual(malformed, { page: 'module', moduleId: 'core.mail', path: '/m/core.mail/ui/' });
  assert.deepEqual(searchTarget({ ...hit, deep_link: undefined, item_id: undefined }, [mailNav]), malformed);
});

// --- Live updates ----------------------------------------------------------

test('bursts coalesce per domain and malformed frames do nothing', (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const calls = [];
  const updates = liveUpdates((domain) => calls.push(domain));
  for (const event of ['mail.received', 'mail.enriched', 'calendar.updated', 'approvals.created', 'approvals.resolved', 'module.lifecycle', 'notify.push'])
    updates.receive(JSON.stringify({ event }));
  for (const frame of ['bad', 'null', '{"event":1}', '{"event":"nodot"}', '{}']) updates.receive(frame);
  t.mock.timers.tick(299);
  assert.deepEqual(calls, []);
  t.mock.timers.tick(1);
  assert.deepEqual(calls, ['widgets', 'approvals', 'manifest']);
});

test('a new event restarts the quiet period and dispose cancels pending refreshes', (t) => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const calls = [];
  const updates = liveUpdates((domain) => calls.push(domain));
  updates.receive('{"event":"mail.received"}');
  t.mock.timers.tick(200);
  updates.receive('{"event":"mail.received"}');
  t.mock.timers.tick(200);
  assert.deepEqual(calls, []);
  t.mock.timers.tick(100);
  assert.deepEqual(calls, ['widgets']);
  updates.receive('{"event":"module.lifecycle"}');
  updates.dispose();
  t.mock.timers.tick(300);
  assert.equal(calls.length, 1);
});

// --- API client ------------------------------------------------------------

test('unauthorized responses expire the workspace even without JSON', async () => {
  global.window = new EventTarget();
  let expired = false;
  window.addEventListener('session-expired', () => {
    expired = true;
  });
  global.fetch = async () => new Response('', { status: 401 });
  await assert.rejects(api.uiManifest());
  assert.ok(expired);
});

test('server errors surface the message Core sent', async () => {
  global.fetch = async () => Response.json({ error: 'cannot remove the last sign-in method' }, { status: 409 });
  await assert.rejects(api.deletePasskey('pk1'), /cannot remove the last sign-in method/);
});

test('the web client carries no module-specific API', () => {
  for (const name of ['mail', 'events', 'addEvent', 'classify', 'network']) assert.equal(name in api, false, name);
});

test('shell data comes from the manifest, widgets and health endpoints', async () => {
  const calls = recordFetch({});
  await api.uiManifest();
  await api.dashboardWidgets();
  await api.health();
  await api.listApprovals();
  assert.deepEqual(
    calls.map((c) => c.method + ' ' + c.path),
    ['GET /api/ui/manifest', 'GET /api/dashboard/widgets', 'GET /api/healthz', 'GET /api/approvals'],
  );
});

test('module lifecycle calls hit the documented endpoints', async () => {
  const calls = recordFetch({});
  await api.installModule('core.llm-sorter', { env: { OLLAMA_URL: 'http://ollama:11434' } });
  await api.startModule('core.mail');
  await api.stopModule('core.mail');
  await api.restartModule('core.mail');
  await api.updateModule('core.mail');
  await api.uninstallModule('core.mail', true);
  await api.approveModule('core.mail', 'abc');
  await api.registerModule('id: x.y');
  assert.deepEqual(
    calls.map((c) => c.method + ' ' + c.path.split('?')[0]),
    [
      'POST /api/modules/core.llm-sorter/install',
      'POST /api/modules/core.mail/start',
      'POST /api/modules/core.mail/stop',
      'POST /api/modules/core.mail/restart',
      'POST /api/modules/core.mail/update',
      'DELETE /api/modules/core.mail/container',
      'POST /api/modules/core.mail/approve',
      'POST /api/modules/register',
    ],
  );
  assert.deepEqual(calls[0].body.env, { OLLAMA_URL: 'http://ollama:11434' });
});

test('account calls keep their methods and bodies', async () => {
  const calls = recordFetch({});
  await api.setPassword({ current_password: 'old', new_password: '' });
  await api.deletePasskey('a/b');
  await api.deleteUser('u1');
  await api.activate('core.classic-split', 'dark');
  await api.resolveApproval('ap1', 'approved');
  assert.deepEqual(
    calls.map((c) => c.method + ' ' + c.path),
    [
      'PUT /api/auth/password',
      'DELETE /api/auth/passkeys/a%2Fb',
      'DELETE /api/users/u1',
      'PUT /api/skins/active',
      'POST /api/approvals/ap1/resolve',
    ],
  );
  assert.deepEqual(calls[0].body, { current_password: 'old', new_password: '' });
  assert.deepEqual(calls[3].body, { skin_id: 'core.classic-split', scheme: 'dark' });
});

test('pairing and session calls hit the documented endpoints', async () => {
  const calls = recordFetch({});
  await api.pairCreate();
  await api.listSessions();
  await api.revokeSession('a/b');
  assert.deepEqual(
    calls.map((c) => c.method + ' ' + c.path),
    ['POST /api/auth/pair/create', 'GET /api/auth/sessions', 'DELETE /api/auth/sessions/a%2Fb'],
  );
  assert.equal(calls[0].body, undefined, 'creating a code sends nothing: Core pairs the signed-in user');
});

test('module configuration and logs hit the documented endpoints', async () => {
  const calls = recordFetch({});
  await api.moduleConfig('core.mail');
  await api.updateModuleConfig('core.mail', { MAIL_INITIAL_SYNC_DAYS: '14', OLLAMA_URL: null });
  await api.moduleLogs('core.mail');
  await api.moduleLogs('community/notes', 500);
  assert.deepEqual(
    calls.map((c) => c.method + ' ' + c.path),
    [
      'GET /api/modules/core.mail/config',
      'PUT /api/modules/core.mail/config',
      'GET /api/modules/core.mail/logs?tail=120',
      'GET /api/modules/community%2Fnotes/logs?tail=500',
    ],
  );
  assert.deepEqual(calls[1].body, { env: { MAIL_INITIAL_SYNC_DAYS: '14', OLLAMA_URL: null } });
});

// --- Modules ---------------------------------------------------------------

test('available modules are the store catalog; everything else is installed', () => {
  const modules = [
    record({ id: 'core.mail' }),
    record({ id: 'core.calendar', status: 'available' }),
    record({ id: 'core.tailscale', status: 'pending_approval' }),
    record({ id: 'core.llm-sorter', status: 'disabled' }),
  ];
  const { installed, catalog, active } = partitionModules(modules);
  assert.deepEqual(installed.map((m) => m.id), ['core.mail', 'core.tailscale', 'core.llm-sorter']);
  assert.deepEqual(catalog.map((m) => m.id), ['core.calendar']);
  assert.deepEqual(active.map((m) => m.id), ['core.mail']);
});

test('module state reads status first, then health, then the container', () => {
  const state = (overrides) => moduleState(record(overrides));
  assert.deepEqual(state({ status: 'available', healthy: true }), { label: 'Not installed', tone: 'neutral' });
  assert.deepEqual(state({ status: 'pending_approval', healthy: true }), { label: 'Needs approval', tone: 'warning' });
  assert.deepEqual(state({ status: 'disabled' }), { label: 'Disabled', tone: 'neutral' });
  assert.deepEqual(state({}), { label: 'Online', tone: 'positive' });
  assert.deepEqual(state({ healthy: false, container: { state: 'running' } }), { label: 'Starting…', tone: 'warning' });
  assert.deepEqual(state({ healthy: false, container: { state: 'exited' } }), { label: 'Stopped', tone: 'warning' });
  assert.deepEqual(state({ healthy: false }), { label: 'Not installed', tone: 'warning' });
  assert.deepEqual(state({ healthy: false, manifest: { runtime: { type: 'external' }, permissions: {} } }), {
    label: 'Offline',
    tone: 'danger',
  });
});

test('first-party modules get the install fields Core accepts; others are free-form', () => {
  assert.deepEqual(installFields('core.llm-sorter').map((f) => f.env), ['OLLAMA_URL', 'OLLAMA_MODEL', 'OPENAI_BASE_URL', 'LLM_API_KEY']);
  assert.deepEqual(installFields('core.tailscale').map((f) => f.env), ['TAILSCALE_AUTH_KEY']);
  assert.ok(installFields('core.tailscale')[0].secret);
  assert.deepEqual(installFields('core.calendar'), []);
  assert.equal(installFields('community.notes'), undefined);
});

test('install env drops blanks, trims values and names the first invalid key', () => {
  assert.deepEqual(
    installEnv([
      ['OLLAMA_URL', ' http://ollama:11434 '],
      ['OLLAMA_MODEL', ''],
      ['', ''],
    ]),
    { env: { OLLAMA_URL: 'http://ollama:11434' } },
  );
  assert.deepEqual(installEnv([]), { env: {} });
  assert.equal(installEnv([['lower_case', 'x']]).invalid, 'lower_case');
  assert.equal(installEnv([['1BAD', 'x']]).invalid, '1BAD');
  assert.equal(installEnv([['', 'orphan value']]).invalid, '(empty name)');
  assert.deepEqual(installEnv([['OK_KEY', 'v'], ['bad key', 'v']]).env, {}, 'nothing is sent when one key is invalid');
});

test('egress is summarised from the manifest permissions', () => {
  assert.equal(egressSummary(record()), 'Isolated · no egress');
  const m = record({
    manifest: {
      runtime: { type: 'container' },
      permissions: { network: { egress: [{ description: 'IMAP servers', ports: [993, 465] }, { description: 'Ollama' }] } },
    },
  });
  assert.equal(egressSummary(m), 'IMAP servers (993, 465) · Ollama');
});

const sorterConfig = {
  module_id: 'core.llm-sorter',
  image: 'ghcr.io/homecore/llm-sorter:1.2.0',
  env: { OLLAMA_URL: 'http://ollama:11434', OLLAMA_MODEL: 'qwen3.5:4b' },
  secrets: { LLM_API_KEY: { configured: true } },
  keys: ['LLM_API_KEY', 'OLLAMA_MODEL', 'OLLAMA_URL', 'OPENAI_BASE_URL'],
  overridden: ['OLLAMA_URL', 'LLM_API_KEY'],
  free_form: false,
};

test('the local model placeholder names the default Core ships', () => {
  assert.equal(installFields('core.llm-sorter').find((f) => f.env === 'OLLAMA_MODEL').placeholder, 'qwen3.5:4b');
});

test('configuration fields keep the install order and never carry a secret value', () => {
  const fields = configFields('core.llm-sorter', sorterConfig);
  assert.deepEqual(fields.map((f) => f.env), ['OLLAMA_URL', 'OLLAMA_MODEL', 'OPENAI_BASE_URL', 'LLM_API_KEY']);
  assert.deepEqual(
    fields.map((f) => [f.value, f.secret, f.configured, f.overridden]),
    [
      ['http://ollama:11434', false, false, true],
      ['qwen3.5:4b', false, false, false],
      ['', false, false, false],
      ['', true, true, true],
    ],
  );
  assert.equal(fields[0].label, 'Ollama URL');
});

test('a free-form module lists what it has, by name', () => {
  const fields = configFields('community.notes', {
    module_id: 'community.notes',
    image: 'ghcr.io/you/notes:latest',
    env: { ZED: '1', ALPHA: 'a' },
    secrets: { API_TOKEN: { configured: true } },
    keys: [],
    overridden: ['ZED', 'ALPHA', 'API_TOKEN'],
    free_form: true,
  });
  assert.deepEqual(fields.map((f) => [f.env, f.label, f.secret]), [
    ['ALPHA', 'ALPHA', false],
    ['API_TOKEN', 'API_TOKEN', true],
    ['ZED', 'ZED', false],
  ]);
});

test('a configuration save sends only what changed', () => {
  const fields = configFields('core.llm-sorter', sorterConfig);
  const changes = (values, reset = [], added = []) => configChanges(fields, values, reset, added);
  assert.deepEqual(changes({}), { env: {} }, 'an untouched form changes nothing');
  assert.deepEqual(changes({ OLLAMA_MODEL: ' llama3 ' }).env, { OLLAMA_MODEL: 'llama3' });
  assert.deepEqual(changes({ OLLAMA_MODEL: 'qwen3.5:4b' }).env, {}, 'retyping the same value is no change');
  assert.deepEqual(changes({ OLLAMA_URL: ' ' }).env, { OLLAMA_URL: null }, 'a cleared field goes back to the default');
  assert.deepEqual(changes({ LLM_API_KEY: '' }).env, {}, 'a blank secret keeps the stored one');
  assert.deepEqual(changes({ LLM_API_KEY: 'sk-new' }).env, { LLM_API_KEY: 'sk-new' });
  assert.deepEqual(changes({ LLM_API_KEY: 'sk-new' }, ['LLM_API_KEY']).env, { LLM_API_KEY: null }, 'reset wins');
  assert.deepEqual(changes({}, [], [['EXTRA_FLAG', ' 1 '], ['', '']]).env, { EXTRA_FLAG: '1' });
  assert.deepEqual(changes({ OLLAMA_MODEL: 'x' }, [], [['bad key', 'v']]), { env: {}, invalid: 'bad key' });
});

test('an image reference is shown as its name and tag', () => {
  const digest = 'sha256:' + 'a'.repeat(64);
  assert.deepEqual(imageRef('ghcr.io/homecore/homecore-mail:0.2.0'), { name: 'homecore-mail', tag: '0.2.0' });
  assert.deepEqual(imageRef('nginx'), { name: 'nginx', tag: 'latest' });
  assert.deepEqual(imageRef('localhost:5000/mail'), { name: 'mail', tag: 'latest' }, 'a registry port is not a tag');
  assert.deepEqual(imageRef(' registry.example:5000/team/mail:1.0 '), { name: 'mail', tag: '1.0' });
  assert.deepEqual(imageRef('ghcr.io/x/mail@' + digest), { name: 'mail', tag: 'sha256:aaaaaaaaaaaa' });
  assert.deepEqual(imageRef('ghcr.io/x/mail:1.0@' + digest), { name: 'mail', tag: 'sha256:aaaaaaaaaaaa' });
  assert.deepEqual(imageRef(digest), { name: '', tag: 'sha256:aaaaaaaaaaaa' });
  for (const empty of [undefined, '', '  ']) assert.equal(imageRef(empty), undefined);
});

test('log output splits into lines with the engine timestamp set apart', () => {
  assert.deepEqual(
    logLines('2026-12-20T10:00:00.123456789Z started\n2026-12-20T11:00:01.5+01:00 next\n\nplain line\n'),
    [
      { time: '2026-12-20T10:00:00Z', text: 'started' },
      { time: '2026-12-20T11:00:01+01:00', text: 'next' },
      { time: '', text: '' },
      { time: '', text: 'plain line' },
    ],
  );
  assert.deepEqual(logLines('2026-12-20T10:00:00Z'), [{ time: '2026-12-20T10:00:00Z', text: '' }]);
  assert.deepEqual(logLines(''), []);
  assert.deepEqual(logLines('\n'), []);
});

// --- Account safety --------------------------------------------------------

test('the last way to sign in can never be removed', () => {
  assert.equal(canDeletePasskey(1, false), false);
  assert.equal(canDeletePasskey(1, true), true);
  assert.equal(canDeletePasskey(2, false), true);
  assert.equal(canRemovePassword(0, true), false);
  assert.equal(canRemovePassword(1, true), true);
  assert.equal(canRemovePassword(1, false), false, 'no password to remove');
});

// --- Devices ---------------------------------------------------------------

test('a pairing countdown rounds up, stops at zero and reads as m:ss', () => {
  const now = Date.parse('2026-12-20T12:00:00Z');
  const at = (ms) => new Date(now + ms).toISOString();
  assert.equal(secondsLeft(at(300_000), now), 300);
  assert.equal(secondsLeft(at(299_200), now), 300, 'a started second still counts');
  assert.equal(secondsLeft(at(1), now), 1);
  assert.equal(secondsLeft(at(0), now), 0);
  assert.equal(secondsLeft(at(-5000), now), 0, 'an expired code never goes negative');
  assert.equal(secondsLeft(undefined, now), 0);
  assert.equal(secondsLeft('not a date', now), 0);
  assert.deepEqual([300, 61, 9, 0, -3].map(clock), ['5:00', '1:01', '0:09', '0:00', '0:00']);
});

test('a session label picks the device icon', () => {
  for (const phone of ['Pixel 9', 'HomeCore Android', 'Paired device', 'Safari on iPhone', 'iOS app'])
    assert.equal(deviceKind(phone), 'phone', phone);
  for (const desktop of ['Firefox on Windows', 'Chrome on macOS', 'Web browser', ''])
    assert.equal(deviceKind(desktop), 'desktop', desktop);
});

test('recovery commands are safe to paste whatever the names contain', () => {
  const commands = recoveryCommands(' my_core ', 'flo').map((c) => c.command);
  assert.deepEqual(commands, [
    'docker exec -it my_core /app/homecore auth list-users',
    'docker exec -it my_core /app/homecore auth reset-passkey --username flo',
    'docker exec -it my_core /app/homecore auth reset-password --username flo',
    'docker exec -it my_core /app/homecore auth clear-passkeys --username flo',
    'docker logs --tail 200 my_core',
    'docker restart my_core',
  ]);
  for (const hostile of ['core; rm -rf /', '$(reboot)', 'a b', '-rm', ''])
    assert.equal(recoveryCommands(hostile, 'flo')[5].command, 'docker restart ' + defaultCoreContainer, hostile);
  assert.ok(recoveryCommands('core', "o'brien x")[1].command.endsWith(`--username 'o'\\''brien x'`));
  assert.ok(recoveryCommands('core', '$(id)')[1].command.endsWith(`--username '$(id)'`));
  assert.deepEqual(['homecore-core-1', ' core.1 ', '', '-bad', 'a b', 'x'.repeat(129)].map(validContainerName), [
    true,
    true,
    false,
    false,
    false,
    false,
  ]);
});

// --- QR code ---------------------------------------------------------------

// Checked against an independent reader when the encoder was written: this
// matrix decodes back to `pairLink` at error correction level M.
const pairLink = 'homecore-pair://home.example:8080?code=ABCD-EFGH';
const pairLinkCode = [
  '#######.#...#...#.#..#..#.#######',
  '#.....#.#..##....#.##.#.#.#.....#',
  '#.###.#.#..#....###.##.##.#.###.#',
  '#.###.#...#.#..#...#....#.#.###.#',
  '#.###.#.##...###.##.#..#..#.###.#',
  '#.....#..####....#..####..#.....#',
  '#######.#.#.#.#.#.#.#.#.#.#######',
  '.........#..###....##............',
  '#..#######.....#.#.#..##.#..#.###',
  '.#..##.#.###...##..##.##...###.#.',
  '.#.#..###..#..#####...##.#.##...#',
  '##..##...#....#..#..#.####..#.#..',
  '###.#.#.###..#########..#.#..#.##',
  '..#.##.....#....##.#.#.####..#.#.',
  '.#..###...#.###.#.#.....#...##...',
  '.###.......#.#.#..##.....######.#',
  '.#..###.#.#.#......##..##.#.##...',
  '#.##.....###.#.#..###.#...###..##',
  '#.#####.#.##.####..#...#.##...###',
  '#.####.#....###.####..#.#.#######',
  '..#####....#.#......##..#..#...##',
  '#.####....###.#.#.#.###...###.#..',
  '#...#.####.###.####...##.#.#...##',
  '#.###...#..###..##......##.##.#..',
  '####.###.####..##..##..#######.##',
  '........#...#.###.#..#..#...###..',
  '#######.###..#.##.#######.#.####.',
  '#.....#.#..#.##.#..#..###...###.#',
  '#.###.#.#.#.#.##.#####.#######..#',
  '#.###.#.#..#.#......######.....##',
  '#.###.#..#.#....##..#####...#..##',
  '#.....#..###.#.##.......#########',
  '#######.##...##..#.....######....',
];
const drawn = (qr) => qr.modules.map((row) => row.map((dark) => (dark ? '#' : '.')).join(''));

/** Both copies of the 15 format bits, unmasked. */
function formatInfo(qr) {
  const at = (x, y) => (qr.modules[y][x] ? 1 : 0);
  const first = [];
  const second = [];
  for (let i = 0; i <= 5; i++) first.push(at(8, i));
  first.push(at(8, 7), at(8, 8), at(7, 8));
  for (let i = 9; i <= 14; i++) first.push(at(14 - i, 8));
  for (let i = 0; i <= 7; i++) second.push(at(qr.size - 1 - i, 8));
  for (let i = 8; i <= 14; i++) second.push(at(8, qr.size - 15 + i));
  return [first, second].map((bits) => bits.reduce((sum, bit, i) => sum | (bit << i), 0) ^ 0x5412);
}

test('a pairing link encodes to the QR code a reader decoded', () => {
  const qr = encodeQr(pairLink);
  assert.equal(qr.version, 4);
  assert.equal(qr.size, 33);
  assert.deepEqual(drawn(qr), pairLinkCode);
});

test('every QR version carries its finder, timing and format patterns', () => {
  const finder = ['#######', '#.....#', '#.###.#', '#.###.#', '#.###.#', '#.....#', '#######'];
  for (let version = 1; version <= maxQrVersion; version++) {
    const qr = encodeQr('x'.repeat(qrCapacity(version)));
    const rows = drawn(qr);
    const n = qr.size;
    assert.equal(qr.version, version);
    assert.equal(n, 17 + 4 * version);
    assert.ok(rows.length === n && rows.every((row) => row.length === n), 'square');
    for (const [x, y] of [[0, 0], [n - 7, 0], [0, n - 7]])
      assert.deepEqual(rows.slice(y, y + 7).map((row) => row.slice(x, x + 7)), finder, `finder at ${x},${y} of version ${version}`);
    for (let i = 8; i < n - 8; i++) {
      assert.equal(rows[6][i], i % 2 ? '.' : '#', 'horizontal timing');
      assert.equal(rows[i][6], i % 2 ? '.' : '#', 'vertical timing');
    }
    assert.equal(rows[n - 8][8], '#', 'the dark module');

    const [first, second] = formatInfo(qr);
    assert.equal(first, second, 'both format copies agree');
    const data = first >>> 10;
    let remainder = data;
    for (let i = 0; i < 10; i++) remainder = (remainder << 1) ^ ((remainder >>> 9) * 0x537);
    assert.equal(first & 0x3ff, remainder, 'the format bits are a valid BCH codeword');
    assert.equal(data >>> 3, 0, 'error correction level M');
  }
});

test('the QR version follows the byte length, and too much text is refused', () => {
  assert.deepEqual(
    Array.from({ length: maxQrVersion }, (_, i) => qrCapacity(i + 1)),
    [14, 26, 42, 62, 84, 106, 122, 152, 180, 213],
  );
  for (let version = 1; version < maxQrVersion; version++)
    assert.equal(encodeQr('y'.repeat(qrCapacity(version) + 1)).version, version + 1);
  assert.equal(encodeQr('ü'.repeat(7)).version, 1, '14 bytes of UTF-8 fit version 1');
  assert.equal(encodeQr('ü'.repeat(8)).version, 2, 'length is counted in bytes, not characters');
  assert.equal(encodeQr('').version, 1);
  assert.equal(encodeQr('z'.repeat(qrCapacity(maxQrVersion) + 1)), undefined);
});

test('different text gives a different code, the same text the same one', () => {
  const other = encodeQr(pairLink.replace('ABCD-EFGH', 'ABCD-EFGJ'));
  assert.notDeepEqual(drawn(other), pairLinkCode);
  assert.deepEqual(drawn(encodeQr(pairLink)), pairLinkCode);
});

test('the SVG path draws one rectangle per run of dark modules inside the quiet zone', () => {
  const qr = { size: 3, version: 0, modules: [[true, true, false], [false, false, false], [true, false, true]] };
  assert.deepEqual(qrPath(qr), { d: 'M4 4h2v1h-2zM4 6h1v1h-1zM6 6h1v1h-1z', box: 3 + 2 * qrQuietZone });
  assert.deepEqual(qrPath(qr, 0), { d: 'M0 0h2v1h-2zM0 2h1v1h-1zM2 2h1v1h-1z', box: 3 });
  const real = qrPath(encodeQr(pairLink));
  assert.equal(real.box, 33 + 8);
  const dark = pairLinkCode.join('').split('#').length - 1;
  const widths = [...real.d.matchAll(/h(\d+)v1/g)].reduce((sum, m) => sum + Number(m[1]), 0);
  assert.equal(widths, dark, 'the runs cover every dark module exactly once');
});

// --- Presentation ----------------------------------------------------------

test('greeting follows the local hour', () => {
  assert.deepEqual([0, 4, 5, 11, 12, 17, 18, 23].map(greeting), [
    'Good night',
    'Good night',
    'Good morning',
    'Good morning',
    'Good afternoon',
    'Good afternoon',
    'Good evening',
    'Good evening',
  ]);
});

test('relative time reads naturally and ignores bad input', () => {
  const now = Date.parse('2026-12-20T12:00:00Z');
  const ago = (ms) => relativeTime(new Date(now - ms).toISOString(), now);
  const minute = 60_000,
    hour = 60 * minute,
    day = 24 * hour;
  assert.equal(ago(20_000), 'just now');
  assert.equal(ago(-5 * minute), 'just now', 'clock skew');
  assert.equal(ago(5 * minute), '5 min ago');
  assert.equal(ago(59 * minute), '59 min ago');
  assert.equal(ago(3 * hour), '3 h ago');
  assert.equal(ago(day), 'yesterday');
  assert.equal(ago(12 * day), '12 days ago');
  assert.match(ago(90 * day), /2026/);
  assert.equal(relativeTime(undefined, now), '');
  assert.equal(relativeTime('not a date', now), '');
});

test('uptime shows its two largest units', () => {
  const minute = 60,
    hour = 60 * minute,
    day = 24 * hour;
  assert.deepEqual(
    [0, 59, 10 * minute, hour, 5 * hour + 12 * minute + 40, day, 3 * day + 4 * hour + 59 * minute].map(formatUptime),
    ['under a minute', 'under a minute', '10 min', '1 h', '5 h 12 min', '1 d', '3 d 4 h'],
  );
  for (const missing of [undefined, -1, NaN, Infinity]) assert.equal(formatUptime(missing), '', String(missing));
});

test('approval payloads preview their scalar fields with readable labels', () => {
  const fields = payloadFields({
    title: 'Dentist',
    start_iso: '2027-01-02T10:00:00Z',
    all_day: false,
    attendees: ['a@test'],
    location: '  ',
    _internal: 'x',
    duration_min: 45,
    nested: { a: 1 },
    note: 'n'.repeat(200),
  });
  assert.deepEqual(
    fields.map((f) => [f.label, f.time]),
    [
      ['Title', false],
      ['Start', true],
      ['All day', false],
      ['Duration min', false],
      ['Note', false],
    ],
  );
  assert.equal(fields[2].value, 'No');
  assert.equal(payloadFields({ confirmed: true })[0].value, 'Yes');
  assert.equal(fields[4].value.length, 160);
  assert.ok(fields[4].value.endsWith('…'));
  assert.equal(payloadFields({ a: 1, b: 2, c: 3 }, 2).length, 2);
  assert.deepEqual(payloadFields(undefined), []);
  assert.equal(payloadFields({ when: '2027-13-45T99:99' })[0].time, false, 'looks like a date but is not one');
});

// --- Skins -----------------------------------------------------------------

test('low contrast outlines use the skin’s accessible text token', () => {
  assert.equal(controlBorder('#7c9488', '#425c54', ['#eef2ed', '#ffffff']), '#425c54');
  assert.equal(controlBorder('#637d7d', '#a5b7b1', ['#0c1316']), '#637d7d');
});

test('the skin message carries resolved tokens for a module frame', () => {
  const inline = { '--accent': 'var(--brand)', '--surface-base': '#0c1316', color: 'red' };
  const resolved = { '--accent': ' #bcee91 ', '--radius': '12px', '--control': '38px', '--success': '#77e4b7' };
  const root = {
    style: { [Symbol.iterator]: () => Object.keys(inline)[Symbol.iterator](), getPropertyValue: (name) => inline[name] ?? '' },
    dataset: { scheme: 'light' },
  };
  const message = skinMessage(root, { getPropertyValue: (name) => resolved[name] ?? '' });
  assert.equal(message.type, 'homecore:skin');
  assert.equal(message.scheme, 'light');
  assert.equal(message.vars['--accent'], '#bcee91', 'computed value wins and is trimmed');
  assert.equal(message.vars['--surface-base'], '#0c1316', 'falls back to the inline value');
  assert.equal(message.vars['--radius'], '12px', 'derived tokens are included');
  assert.equal(message.vars['--success'], '#77e4b7');
  assert.equal('color' in message.vars, false, 'only custom properties travel');
  assert.equal('--space-1' in message.vars, false, 'unresolved tokens are omitted');
  assert.equal(skinMessage({ ...root, dataset: {} }, { getPropertyValue: () => '' }).scheme, 'dark');
});

test('updateBadgeLabel never shows a lower or equal version than installed', () => {
  assert.equal(updateBadgeLabel('0.2.4', '0.2.1'), 'Update available');
  assert.equal(updateBadgeLabel('0.2.4', '0.2.4'), 'Update available');
  assert.equal(updateBadgeLabel('0.2.4', ''), 'Update available');
  assert.equal(updateBadgeLabel('0.2.4', undefined), 'Update available');
  assert.equal(updateBadgeLabel('0.2.4', '0.2.6'), 'Update v0.2.6');
  assert.equal(updateBadgeLabel('v0.2.0-rc.1', 'v0.2.0'), 'Update v0.2.0');
  assert.equal(updateBadgeLabel('0.2.0', '0.2.0-rc.2'), 'Update available');
  assert.equal(updateBadgeLabel(undefined, '0.2.6'), 'Update v0.2.6');
});
