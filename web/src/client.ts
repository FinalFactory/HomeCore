import type { EgressRule, ModuleRecord, NavEntry, SearchResult } from './api';

// --- Routing ---------------------------------------------------------------
// Core owns four kinds of page. Everything a module shows lives in a frame.

export const coreSections = ['account', 'appearance', 'users', 'modules', 'system'] as const;
export type CoreSection = (typeof coreSections)[number];
export const adminSections: readonly CoreSection[] = ['users', 'modules', 'system'];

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
    { env: 'OLLAMA_MODEL', label: 'Ollama model', placeholder: 'qwen2.5:7b' },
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

export const egressLabel = (rule: EgressRule) => rule.description + (rule.ports?.length ? ' (' + rule.ports.join(', ') + ')' : '');

export function egressSummary(m: ModuleRecord) {
  const rules = m.manifest.permissions.network?.egress ?? [];
  return rules.length ? rules.map(egressLabel).join(' · ') : 'Isolated · no egress';
}

// --- Account safety --------------------------------------------------------
// Core refuses both of these too; the UI explains it before the request fails.

/** The last passkey can only go when a password remains as a way in. */
export const canDeletePasskey = (passkeyCount: number, hasPassword: boolean) => hasPassword || passkeyCount > 1;
/** A password can only be removed when at least one passkey remains. */
export const canRemovePassword = (passkeyCount: number, hasPassword: boolean) => hasPassword && passkeyCount > 0;

// --- Presentation helpers --------------------------------------------------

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
