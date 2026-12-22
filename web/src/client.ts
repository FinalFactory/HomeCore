import type { EgressRule, ModuleConfig, ModuleRecord, NavEntry, SearchResult } from './api';

// --- Routing ---------------------------------------------------------------
// Core owns four kinds of page. Everything a module shows lives in a frame.

export const coreSections = ['account', 'appearance', 'users', 'modules', 'assistant', 'system'] as const;
export type CoreSection = (typeof coreSections)[number];
export const adminSections: readonly CoreSection[] = ['users', 'modules', 'assistant', 'system'];

export type Route =
  | { page: 'home' }
  | { page: 'approvals' }
  | { page: 'settings'; section: CoreSection }
  | { page: 'settings'; section: 'module'; moduleId: string }
  | { page: 'module'; moduleId: string; path: string };

const origin = 'http://core.invalid';
const moduleIdPattern = /^[a-z0-9]+\.[a-z0-9-]+$/; // same shape the SDK enforces for module.yaml ids
const isCoreSection = (value: string): value is CoreSection => (coreSections as readonly string[]).includes(value);

/**
 * Normalizes a module URL and rejects anything that is not a same-origin path
 * below `/m/<module-id>/`. With `owner`, the path must belong to that module,
 * so one module cannot label a frame that shows another module's UI.
 */
export function modulePath(raw: unknown, owner?: string): { moduleId: string; path: string } | undefined {
  if (typeof raw !== 'string' || !raw.startsWith('/m/') || raw.includes('\\')) return;
  let url: URL;
  try {
    url = new URL(raw, origin);
  } catch {
    return;
  }
  const [, prefix, moduleId] = url.pathname.split('/');
  if (url.origin !== origin || prefix !== 'm' || !moduleIdPattern.test(moduleId ?? '')) return;
  if (owner && moduleId !== owner) return;
  return { moduleId, path: url.pathname + url.search + url.hash };
}

/** Maps a browser location (path + query) to the page it shows. Unknown paths open Home. */
export function routeFor(location: string): Route {
  let url: URL;
  try {
    url = new URL(location, origin);
  } catch {
    return { page: 'home' };
  }
  const parts = url.pathname.split('/').filter(Boolean);
  if (parts[0] === 'approvals' && parts.length === 1) return { page: 'approvals' };
  if (parts[0] === 'modules' && parts.length === 1) return { page: 'settings', section: 'modules' };
  if (parts[0] === 'settings') {
    if (parts[1] === 'm' && moduleIdPattern.test(parts[2] ?? '') && parts.length === 3)
      return { page: 'settings', section: 'module', moduleId: parts[2] };
    return { page: 'settings', section: parts.length === 2 && isCoreSection(parts[1]) ? parts[1] : 'account' };
  }
  // `/app/<id>/…` is the shell's address for a module page. `/m/<id>/…` is the
  // module itself (Core proxies it), so it is accepted here but never pushed:
  // reloading that address would load the module without the shell around it.
  if (parts[0] === 'app' || parts[0] === 'm') {
    const target = modulePath('/m' + url.pathname.slice(parts[0].length + 1) + url.search + url.hash);
    if (target) return { page: 'module', ...target };
  }
  return { page: 'home' };
}

export function hrefFor(route: Route): string {
  switch (route.page) {
    case 'home':
      return '/';
    case 'approvals':
      return '/approvals';
    case 'settings':
      return route.section === 'module' ? '/settings/m/' + route.moduleId : '/settings/' + route.section;
    case 'module':
      return '/app' + route.path.slice(2);
  }
}

export const sameRoute = (a: Route, b: Route) => hrefFor(a) === hrefFor(b);

/** Nav entries Core is willing to frame: a valid path inside the entry's own module. */
export function frameable<T extends { module_id: string; path: string }>(entries: T[] | undefined): T[] {
  return (entries ?? []).filter((entry) => modulePath(entry.path, entry.module_id));
}

const deepLinkPattern = /^homecore:\/\/([a-z0-9-]+)(?:\/[\w-]+)*$/i;
const itemPattern = /^[\w-]{1,128}$/;

/**
 * Where a global search hit opens. A hit either carries a module URL, which is
 * framed as-is, or a `homecore://` link, which is handed to the owning module's
 * own UI as `?deep_link=…&item=…`. Core never interprets a module's items.
 */
export function searchTarget(hit: SearchResult, nav: NavEntry[]): Route {
  const link = typeof hit.deep_link === 'string' ? hit.deep_link : '';
  const direct = modulePath(link, hit.module_id || undefined);
  if (direct) return { page: 'module', ...direct };
  const parsed = deepLinkPattern.exec(link);
  if (parsed?.[1].toLowerCase() === 'approvals') return { page: 'approvals' };
  const entries = frameable(nav);
  const entry =
    entries.find((n) => n.module_id === hit.module_id) ??
    (parsed ? entries.find((n) => n.module_id.split('.')[1] === parsed[1].toLowerCase()) : undefined);
  if (!entry) return { page: 'home' };
  const url = new URL(entry.path, origin);
  if (parsed) url.searchParams.set('deep_link', link);
  if (itemPattern.test(hit.item_id ?? '')) url.searchParams.set('item', hit.item_id);
  return { page: 'module', moduleId: entry.module_id, path: url.pathname + url.search };
}

// --- Live updates ----------------------------------------------------------

export type Domain = 'approvals' | 'manifest' | 'widgets';
function eventDomain(event: unknown): Domain | undefined {
  if (typeof event !== 'string' || !/^[\w-]+\.[\w.-]+$/.test(event)) return;
  if (event === 'module.lifecycle') return 'manifest';
  if (event.startsWith('approvals.')) return 'approvals';
  if (event.startsWith('notify.')) return; // delivery only, no state behind it
  return 'widgets'; // any other module event may change what its widget reports
}

export function liveUpdates(refresh: (domain: Domain) => void) {
  const pending = new Map<Domain, ReturnType<typeof setTimeout>>();
  return {
    receive(raw: string) {
      let event: unknown;
      try {
        event = JSON.parse(raw)?.event;
      } catch {
        return;
      }
      const domain = eventDomain(event);
      if (!domain) return;
      clearTimeout(pending.get(domain));
      pending.set(
        domain,
        setTimeout(() => {
          pending.delete(domain);
          refresh(domain);
        }, 300),
      );
    },
    dispose() {
      pending.forEach((timer) => clearTimeout(timer));
      pending.clear();
    },
  };
}

// --- Modules ---------------------------------------------------------------

export type Tone = 'positive' | 'warning' | 'danger' | 'info' | 'neutral';
export interface ModuleState {
  label: string;
  tone: Tone;
}

export const isContainer = (m: ModuleRecord) => m.manifest.runtime.type === 'container';

/** Store catalog entries are `available`; every other status has been brought into this home. */
export function partitionModules(modules: ModuleRecord[]) {
  const installed = modules.filter((m) => m.status !== 'available');
  const catalog = modules.filter((m) => m.status === 'available');
  return { installed, catalog, active: installed.filter((m) => m.status === 'active') };
}

export function moduleState(m: ModuleRecord): ModuleState {
  if (m.status === 'available') return { label: 'Not installed', tone: 'neutral' };
  if (m.status === 'pending_approval') return { label: 'Needs approval', tone: 'warning' };
  if (m.status === 'disabled') return { label: 'Disabled', tone: 'neutral' };
  if (m.healthy) return { label: 'Online', tone: 'positive' };
  if (m.container) {
    return m.container.state === 'running'
      ? { label: 'Starting…', tone: 'warning' }
      : { label: 'Stopped', tone: 'warning' };
  }
  return isContainer(m) ? { label: 'Not installed', tone: 'warning' } : { label: 'Offline', tone: 'danger' };
}

export interface InstallField {
  env: string;
  label: string;
  placeholder?: string;
  secret?: boolean;
  hint?: string;
}

// Install-time container environment. Core's orchestrator only accepts these
// keys for its first-party images (allowedUserEnvKeys in core/internal/modules);
// community modules take free-form keys instead.
const installFieldsByModule: Record<string, InstallField[]> = {
  'core.mail': [{ env: 'MAIL_INITIAL_SYNC_DAYS', label: 'Initial sync window (days)', placeholder: '30' }],
  'core.llm-sorter': [
    { env: 'OLLAMA_URL', label: 'Ollama URL', placeholder: 'http://host.docker.internal:11434' },
    { env: 'OLLAMA_MODEL', label: 'Ollama model', placeholder: 'qwen3.5:4b' },
    { env: 'OPENAI_BASE_URL', label: 'OpenAI-compatible base URL', placeholder: 'https://api.openai.com' },
    { env: 'LLM_API_KEY', label: 'LLM API key', secret: true, hint: 'Only needed for a cloud provider.' },
  ],
  'core.tailscale': [
    {
      env: 'TAILSCALE_AUTH_KEY',
      label: 'Tailscale auth key',
      placeholder: 'tskey-auth-…',
      secret: true,
      hint: 'Optional. You can also connect later from the module.',
    },
  ],
  'core.calendar': [],
};

/** Known install fields for a module, or `undefined` when it accepts free-form keys. */
export const installFields = (moduleId: string): InstallField[] | undefined => installFieldsByModule[moduleId];

const envKeyPattern = /^[A-Z][A-Z0-9_]{1,63}$/;

/** Builds the install `env` payload. Blank values are left to Core's defaults. */
export function installEnv(entries: [key: string, value: string][]): { env: Record<string, string>; invalid?: string } {
  const env: Record<string, string> = {};
  for (const [rawKey, rawValue] of entries) {
    const key = rawKey.trim();
    const value = rawValue.trim();
    if (!key && !value) continue;
    if (!envKeyPattern.test(key)) return { env: {}, invalid: key || '(empty name)' };
    if (value) env[key] = value;
  }
  return { env };
}

export interface ConfigField extends InstallField {
  /** The value in effect; always empty for a secret, which Core never sends. */
  value: string;
  secret: boolean;
  /** A secret that has a value stored. */
  configured: boolean;
  /** Set by an administrator rather than left to Core's default. */
  overridden: boolean;
}

/**
 * The fields of a running module's configuration: the known ones in their
 * install order with their labels, then anything else by name.
 */
export function configFields(moduleId: string, cfg: ModuleConfig): ConfigField[] {
  const known = installFields(moduleId) ?? [];
  const present = cfg.free_form ? [...Object.keys(cfg.env), ...Object.keys(cfg.secrets)] : cfg.keys;
  const rank = (key: string) => {
    const at = known.findIndex((field) => field.env === key);
    return at < 0 ? known.length : at;
  };
  return [...new Set(present)]
    .sort((a, b) => rank(a) - rank(b) || a.localeCompare(b))
    .map((key) => {
      const secret = key in cfg.secrets;
      return {
        ...(known.find((field) => field.env === key) ?? { env: key, label: key }),
        value: secret ? '' : (cfg.env[key] ?? ''),
        secret,
        configured: secret && cfg.secrets[key].configured,
        overridden: cfg.overridden.includes(key),
      };
    });
}

/**
 * Builds the body of a configuration save from what the form holds. Only real
 * changes are sent: a string sets a variable, `null` removes it so Core's
 * default applies again. A blank secret is left out, because the form never
 * knew its value; removing one is an explicit reset.
 */
export function configChanges(
  fields: ConfigField[],
  values: Record<string, string>,
  reset: string[],
  added: [key: string, value: string][] = [],
): { env: Record<string, string | null>; invalid?: string } {
  const env: Record<string, string | null> = {};
  for (const field of fields) {
    if (reset.includes(field.env)) {
      env[field.env] = null;
      continue;
    }
    const value = (values[field.env] ?? field.value).trim();
    if (field.secret) {
      if (value) env[field.env] = value;
    } else if (value !== field.value) {
      env[field.env] = value || null;
    }
  }
  for (const [rawKey, rawValue] of added) {
    const key = rawKey.trim();
    const value = rawValue.trim();
    if (!key && !value) continue;
    if (!envKeyPattern.test(key)) return { env: {}, invalid: key || '(empty name)' };
    if (value) env[key] = value;
  }
  return { env };
}

export interface ImageRef {
  /** The repository's last path segment, e.g. `homecore-mail`. Empty for a bare image id. */
  name: string;
  /** The tag, or a shortened digest when the image is pinned or untagged. */
  tag: string;
}

const shortDigest = (digest: string) => digest.replace(/^(sha256:[0-9a-f]{12})[0-9a-f]*$/i, '$1');

/** Splits a container image reference into the two parts worth showing in a list. */
export function imageRef(image: string | undefined): ImageRef | undefined {
  const ref = image?.trim();
  if (!ref) return;
  if (/^sha256:[0-9a-f]+$/i.test(ref)) return { name: '', tag: shortDigest(ref) };
  const at = ref.indexOf('@');
  const repoAndTag = at < 0 ? ref : ref.slice(0, at);
  const slash = repoAndTag.lastIndexOf('/');
  const colon = repoAndTag.lastIndexOf(':'); // a colon before the last slash is a registry port
  const repo = colon > slash ? repoAndTag.slice(0, colon) : repoAndTag;
  const tag = at >= 0 ? shortDigest(ref.slice(at + 1)) : colon > slash ? repoAndTag.slice(colon + 1) : 'latest';
  return { name: repo.slice(slash + 1), tag };
}

export interface LogLine {
  /** ISO instant the engine recorded for the line, or '' when it carries none. */
  time: string;
  text: string;
}

const logStamp = /^(\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2})(?:\.\d+)?(Z|[+-]\d{2}:\d{2}) ?/;

/** Splits container log output into lines, separating the engine's timestamp from the text. */
export function logLines(raw: string): LogLine[] {
  const lines = raw.replace(/\n$/, '').split('\n');
  if (lines.length === 1 && !lines[0]) return [];
  return lines.map((line) => {
    const stamp = logStamp.exec(line);
    return stamp ? { time: stamp[1] + stamp[2], text: line.slice(stamp[0].length) } : { time: '', text: line };
  });
}

export const egressLabel = (rule: EgressRule) => rule.description + (rule.ports?.length ? ' (' + rule.ports.join(', ') + ')' : '');

export function egressSummary(m: ModuleRecord) {
  const rules = m.manifest.permissions.network?.egress ?? [];
  return rules.length ? rules.map(egressLabel).join(' · ') : 'Isolated · no egress';
}

function parseSemverParts(raw: string | undefined): { major: number; minor: number; patch: number; pre: string } | undefined {
  if (!raw) return;
  const clean = raw.trim().replace(/^v/i, '').split('+', 1)[0];
  if (!clean) return;
  const dash = clean.indexOf('-');
  const main = dash >= 0 ? clean.slice(0, dash) : clean;
  const pre = dash >= 0 ? clean.slice(dash + 1) : '';
  const parts = main.split('.');
  if (parts.length < 2 || parts.length > 3) return;
  const nums = parts.map((p) => (/^\d+$/.test(p) ? Number(p) : NaN));
  if (nums.some((n) => !Number.isFinite(n))) return;
  return { major: nums[0], minor: nums[1], patch: nums[2] ?? 0, pre };
}

/** Compares two semver strings; returns undefined if either is not parseable semver. */
export function compareSemver(a: string | undefined, b: string | undefined): number | undefined {
  const va = parseSemverParts(a);
  const vb = parseSemverParts(b);
  if (!va || !vb) return;
  if (va.major !== vb.major) return va.major < vb.major ? -1 : 1;
  if (va.minor !== vb.minor) return va.minor < vb.minor ? -1 : 1;
  if (va.patch !== vb.patch) return va.patch < vb.patch ? -1 : 1;
  if (va.pre === vb.pre) return 0;
  if (!va.pre) return 1;
  if (!vb.pre) return -1;
  return va.pre < vb.pre ? -1 : 1;
}

/**
 * Formats the update badge text for a module. Never displays a target version
 * that is equal to or lower than the installed version (e.g. stale catalog vs :latest).
 */
export function updateBadgeLabel(installedVersion: string | undefined, availableVersion: string | undefined): string {
  const avail = availableVersion?.trim().replace(/^v/i, '');
  if (!avail) return 'Update available';
  const inst = installedVersion?.trim().replace(/^v/i, '');
  if (!inst) return `Update v${avail}`;
  const cmp = compareSemver(avail, inst);
  if (cmp !== undefined) return cmp > 0 ? `Update v${avail}` : 'Update available';
  return avail !== inst ? `Update v${avail}` : 'Update available';
}

// --- Account safety --------------------------------------------------------
// Core refuses both of these too; the UI explains it before the request fails.

/** The last passkey can only go when a password remains as a way in. */
export const canDeletePasskey = (passkeyCount: number, hasPassword: boolean) => hasPassword || passkeyCount > 1;
/** A password can only be removed when at least one passkey remains. */
export const canRemovePassword = (passkeyCount: number, hasPassword: boolean) => hasPassword && passkeyCount > 0;

// --- Devices ---------------------------------------------------------------

/** Whole seconds until an instant, never negative; 0 for a missing or unreadable one. */
export function secondsLeft(iso: string | undefined, now = Date.now()): number {
  const then = iso ? Date.parse(iso) : NaN;
  return Number.isFinite(then) ? Math.max(0, Math.ceil((then - now) / 1000)) : 0;
}

/** Seconds as `m:ss`, the way a countdown reads. */
export const clock = (seconds: number) =>
  Math.floor(Math.max(0, seconds) / 60) + ':' + String(Math.floor(Math.max(0, seconds)) % 60).padStart(2, '0');

export type DeviceKind = 'phone' | 'desktop';
/** A guess from the session's label, only used to pick an icon. */
export const deviceKind = (name: string): DeviceKind =>
  /android|iphone|ipad|\bios\b|pixel|galaxy|phone|mobile|tablet|paired device/i.test(name) ? 'phone' : 'desktop';

const containerNamePattern = /^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$/;
const shellSafe = /^[A-Za-z0-9_.@-]+$/;
/** Quotes a value for a POSIX shell unless it is plainly safe as it stands. */
const shellArg = (value: string) => (shellSafe.test(value) ? value : "'" + value.replace(/'/g, "'\\''") + "'");

export const defaultCoreContainer = 'homecore-core-1';
/** Whether Docker would accept this as a container name. */
export const validContainerName = (name: string) => containerNamePattern.test(name.trim());

/**
 * The host commands that recover an account. `container` is typed by the
 * admin and `username` comes from Core; both end up in a shell, so a container
 * name Docker would not accept falls back to the default and the username is quoted.
 */
export function recoveryCommands(container: string, username: string): { label: string; command: string }[] {
  const name = validContainerName(container) ? container.trim() : defaultCoreContainer;
  const auth = 'docker exec -it ' + name + ' /app/homecore auth ';
  const user = ' --username ' + shellArg(username);
  return [
    { label: 'List users and how they sign in', command: auth + 'list-users' },
    { label: 'Create a one-time passkey recovery link (valid 15 minutes)', command: auth + 'reset-passkey' + user },
    { label: 'Set a temporary emergency password', command: auth + 'reset-password' + user },
    { label: 'Remove all passkeys of a user and sign them out everywhere', command: auth + 'clear-passkeys' + user },
    { label: 'Read Core’s recent log output', command: 'docker logs --tail 200 ' + name },
    { label: 'Restart Core', command: 'docker restart ' + name },
  ];
}

// --- Presentation helpers --------------------------------------------------

/** How long Core has been running, in the two largest units: `3 d 4 h`, `5 h 12 min`. */
export function formatUptime(seconds: number | undefined): string {
  if (typeof seconds !== 'number' || !Number.isFinite(seconds) || seconds < 0) return '';
  const minutes = Math.floor(seconds / 60);
  if (minutes < 1) return 'under a minute';
  if (minutes < 60) return minutes + ' min';
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return hours + ' h' + (minutes % 60 ? ' ' + (minutes % 60) + ' min' : '');
  return Math.floor(hours / 24) + ' d' + (hours % 24 ? ' ' + (hours % 24) + ' h' : '');
}

export const greeting = (hour: number) => (hour < 5 ? 'Good night' : hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening');

export function relativeTime(iso: string | undefined, now = Date.now()): string {
  const then = iso ? Date.parse(iso) : NaN;
  if (!Number.isFinite(then)) return '';
  const minutes = Math.floor((now - then) / 60000);
  if (minutes < 1) return 'just now';
  if (minutes < 60) return minutes + ' min ago';
  const hours = Math.floor(minutes / 60);
  if (hours < 24) return hours + ' h ago';
  const days = Math.floor(hours / 24);
  if (days < 30) return days === 1 ? 'yesterday' : days + ' days ago';
  return new Date(then).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });
}

export interface PayloadField {
  label: string;
  value: string;
  /** The value is an ISO instant and should be shown in the viewer's locale. */
  time: boolean;
}

/**
 * A structured preview of an approval payload: its scalar fields, labelled
 * from their keys. Core shows what a module asks for without knowing the module.
 */
export function payloadFields(payload: Record<string, unknown> | undefined, limit = 6): PayloadField[] {
  const fields: PayloadField[] = [];
  for (const [key, raw] of Object.entries(payload ?? {})) {
    if (fields.length === limit) break;
    if (key.startsWith('_') || !['string', 'number', 'boolean'].includes(typeof raw)) continue;
    const text = typeof raw === 'boolean' ? (raw ? 'Yes' : 'No') : String(raw).trim();
    if (!text) continue;
    const words = key.replace(/_(iso|at)$/, '').replace(/[_-]+/g, ' ').trim() || key;
    fields.push({
      label: words.charAt(0).toUpperCase() + words.slice(1),
      value: text.length > 160 ? text.slice(0, 159) + '…' : text,
      time: typeof raw === 'string' && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}/.test(text) && Number.isFinite(Date.parse(text)),
    });
  }
  return fields;
}
