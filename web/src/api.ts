import type { SkinManifest, Scheme } from './skin';

export interface ActiveSkin {
  active_skin: SkinManifest;
  active_scheme: Scheme;
}
/** What identifies the running Core build. Absent on a Core older than 0.2. */
export interface CoreBuild {
  version?: string;
  uptime_seconds?: number;
  go_version?: string;
}
export interface Manifest extends ActiveSkin, CoreBuild {
  app_name: string;
  docker_available?: boolean;
  docker_error?: string;
  /** Only active, running modules. Empty on a fresh install. */
  nav: NavEntry[];
  /** Active, running modules that ship a settings UI. */
  settings_sections?: ModuleSettingsSection[];
  modules: ModuleRecord[];
}
export interface SearchResult {
  module_id: string;
  item_id: string;
  title: string;
  subtitle?: string;
  snippet?: string;
  timestamp: string;
  deep_link: string;
}

export interface User {
  id: string;
  username: string;
  display_name: string;
  role: string;
}

export interface AuthStatus {
  needs_setup: boolean;
  authenticated: boolean;
  has_passkeys?: boolean;
  user?: User;
}

export interface PasskeyInfo {
  id: string;
  name: string;
  created_at: string;
  last_used_at?: string;
}

/** A single-use code that signs one more device in as the user who created it. */
export interface PairingCode {
  code: string;
  expires_at: string;
  /** `homecore-pair://<host>?code=<code>`, for a companion app to open or scan. */
  pair_uri: string;
}

export interface SessionInfo {
  id: string;
  device_name: string;
  created_at: string;
  expires_at: string;
  /** The session this request was made with. */
  current: boolean;
}

export interface UserSummary {
  id: string;
  username: string;
  display_name: string;
  role: string;
  has_password: boolean;
  passkey_count: number;
  created_at: string;
}

export interface ModuleContainer {
  id: string;
  name: string;
  image: string;
  version?: string;
  core_version?: string;
  state: string;
  status: string;
}

export interface ModuleUpdateStatus {
  module_id: string;
  name: string;
  installed_version?: string;
  available_version?: string;
  required_core_version?: string;
  current_image: string;
  target_image: string;
  current_digest?: string;
  remote_digest?: string;
  update_available: boolean;
  compatibility?: 'ok' | 'core_too_low' | 'core_too_high';
  compatibility_message?: string;
  blocked_by_core?: boolean;
  force_update_required?: boolean;
  error?: string;
}

export interface UpdateCheckReport {
  checked_at: string;
  core_version?: string;
  updates_available: number;
  results: ModuleUpdateStatus[];
}

export interface UpdateSettingsState {
  auto_check_enabled: boolean;
  last_report?: UpdateCheckReport;
}

export interface ModuleUpdateResult {
  module_id: string;
  name: string;
  updated: boolean;
  module?: ModuleRecord;
  error?: string;
}

/** The editable environment of a module container. Secret values never leave Core. */
export interface ModuleConfig {
  module_id: string;
  /** The image reference the container was created from. */
  image: string;
  env: Record<string, string>;
  secrets: Record<string, { configured: boolean }>;
  /** The configurable variables. Empty when `free_form`, which accepts any safe name. */
  keys: string[];
  /** Variables an administrator set; the rest show Core's defaults. */
  overridden: string[];
  free_form: boolean;
}

export interface EgressRule {
  description: string;
  ports?: number[];
}

export type ModuleStatus = 'available' | 'active' | 'pending_approval' | 'disabled';

export interface ModuleRecord {
  id: string;
  name: string;
  version: string;
  installed_version?: string;
  core_compatibility?: 'ok' | 'core_too_low' | 'core_too_high';
  core_compatibility_message?: string;
  description: string;
  manifest_sha256?: string;
  status: ModuleStatus;
  endpoint: string;
  healthy: boolean;
  container?: ModuleContainer;
  manifest: {
    runtime: {
      type?: string;
      image?: string;
      port?: number;
      resources?: { memory_limit_mb?: number };
    };
    dependencies?: {
      core_version?: string;
      database?: boolean;
      blob_store?: boolean;
    };
    permissions: {
      api?: string[];
      events?: { subscribe?: string[]; publish?: string[] };
      network?: { egress?: EgressRule[] };
      secrets?: string[];
    };
    ui?: { nav_items?: { label: string; icon?: string; path: string }[] };
  };
  pending_permissions?: {
    added_api?: string[];
    added_subscribe?: string[];
    added_publish?: string[];
    added_secrets?: string[];
    added_egress?: EgressRule[];
  };
}

export interface NavEntry {
  module_id: string;
  label: string;
  icon: string;
  path: string;
  mobile_mode: string;
  healthy: boolean;
}

export interface ModuleSettingsSection {
  module_id: string;
  label: string;
  icon?: string;
  path: string;
  healthy: boolean;
}

export type WidgetTone = 'default' | 'accent' | 'positive' | 'warning' | 'danger' | 'info';
export interface WidgetMetric {
  label: string;
  value: string;
  tone?: WidgetTone;
}
export interface WidgetAlert {
  level: 'info' | 'warning' | 'error';
  message: string;
}
export type WidgetStatus = 'ok' | 'degraded' | 'warning' | 'error' | 'idle';
export interface ModuleWidget {
  module_id: string;
  title: string;
  icon?: string;
  status: WidgetStatus;
  status_text?: string;
  summary?: string;
  metrics?: WidgetMetric[];
  alerts?: WidgetAlert[];
  action_path?: string;
  action_label?: string;
  updated_at: string;
}

export interface ApprovalItem {
  id: string;
  module_id: string;
  title: string;
  description: string;
  payload?: Record<string, unknown>;
  action_type: string;
  status: string;
  created_at: string;
}

type PasskeyChallenge = { challenge_id: string; options: { publicKey: any } };
type PasskeyFinish = { challenge_id: string; name: string; credential: Record<string, unknown> };

export async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'include',
    headers: { 'Content-Type': 'application/json', ...(init?.headers ?? {}) },
    ...init,
  });
  if (res.status === 401) window.dispatchEvent(new Event('session-expired'));
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `HTTP ${res.status}`);
  }
  return data as T;
}

const post = (body?: unknown): RequestInit => ({
  method: 'POST',
  ...(body === undefined ? {} : { body: JSON.stringify(body) }),
});
const moduleUrl = (id: string, action: string) => `/api/modules/${encodeURIComponent(id)}/${action}`;

// Core only. Modules bring their own UI and talk to their own API under /m/<id>/.
export const api = {
  authStatus: () => req<AuthStatus>('/api/auth/status'),
  setup: (body: { username: string; display_name: string; password: string }) =>
    req<{ user: User; token: string }>('/api/auth/setup', post(body)),
  login: (body: { username: string; password: string; device_name?: string }) =>
    req<{ user: User; token: string }>('/api/auth/login', post(body)),
  logout: () => req('/api/auth/logout', post()),

  passkeySetupBegin: (display_name: string) =>
    req<PasskeyChallenge>('/api/auth/passkey/setup/begin', post({ display_name })),
  passkeySetupFinish: (body: PasskeyFinish) =>
    req<{ user: User; token: string }>('/api/auth/passkey/setup/finish', post(body)),
  passkeyLoginBegin: () => req<PasskeyChallenge>('/api/auth/passkey/login/begin', post()),
  passkeyLoginFinish: (body: { challenge_id: string; device_name?: string; credential: Record<string, unknown> }) =>
    req<{ user: User; token: string }>('/api/auth/passkey/login/finish', post(body)),
  recoveryBegin: (token: string) =>
    req<PasskeyChallenge & { user: User }>('/api/auth/recovery/begin', post({ token })),
  recoveryFinish: (body: PasskeyFinish & { token: string; clear_existing: boolean }) =>
    req<{ user: User; token: string }>('/api/auth/recovery/finish', post(body)),
  listPasskeys: () => req<{ passkeys: PasskeyInfo[]; has_password: boolean }>('/api/auth/passkeys'),
  addPasskeyBegin: () => req<PasskeyChallenge>('/api/auth/passkeys/register/begin', post()),
  addPasskeyFinish: (body: PasskeyFinish) => req<PasskeyInfo>('/api/auth/passkeys/register/finish', post(body)),
  deletePasskey: (id: string) => req('/api/auth/passkeys/' + encodeURIComponent(id), { method: 'DELETE' }),
  /** An empty new_password removes the password (passkey-only); Core refuses when no passkey is enrolled. */
  setPassword: (body: { current_password?: string; new_password: string }) =>
    req('/api/auth/password', { method: 'PUT', body: JSON.stringify(body) }),
  pairCreate: () => req<PairingCode>('/api/auth/pair/create', post()),
  listSessions: () => req<{ sessions: SessionInfo[] }>('/api/auth/sessions'),
  revokeSession: (id: string) =>
    req<{ ok: boolean; current: boolean }>('/api/auth/sessions/' + encodeURIComponent(id), { method: 'DELETE' }),
  listUsers: () => req<{ users: UserSummary[] }>('/api/users'),
  createUser: (body: { username: string; display_name: string; password: string; role: string }) =>
    req<{ user: User }>('/api/users', post(body)),
  deleteUser: (id: string) => req('/api/users/' + encodeURIComponent(id), { method: 'DELETE' }),

  health: () => req<CoreBuild & { status: string; service: string; docker_available?: boolean }>('/api/healthz'),
  uiManifest: () => req<Manifest>('/api/ui/manifest'),
  dashboardWidgets: () => req<{ widgets: ModuleWidget[] }>('/api/dashboard/widgets'),
  skins: () => req<ActiveSkin & { skins: SkinManifest[] }>('/api/skins'),
  activate: (skin_id: string, scheme: Scheme) =>
    req<ActiveSkin>('/api/skins/active', { method: 'PUT', body: JSON.stringify({ skin_id, scheme }) }),
  search: (q: string, signal: AbortSignal) =>
    req<{ results: SearchResult[] }>('/api/search?q=' + encodeURIComponent(q), { signal }),

  listModules: () =>
    req<{ docker_available: boolean; docker_error?: string; modules: ModuleRecord[] }>('/api/modules'),
  registerModule: (manifest_yaml: string, endpoint?: string) =>
    req<ModuleRecord>('/api/modules/register', post({ manifest_yaml, endpoint: endpoint || '' })),
  approveModule: (id: string, manifest_sha256?: string) =>
    req<ModuleRecord>(moduleUrl(id, 'approve'), post(manifest_sha256 ? { manifest_sha256 } : {})),
  installModule: (
    id: string,
    body?: { manifest_sha256?: string; image?: string; env?: Record<string, string>; pull_always?: boolean },
  ) => req<ModuleRecord>(moduleUrl(id, 'install'), post(body ?? {})),
  startModule: (id: string) => req<ModuleRecord>(moduleUrl(id, 'start'), post()),
  stopModule: (id: string) => req<ModuleRecord>(moduleUrl(id, 'stop'), post()),
  restartModule: (id: string) => req<ModuleRecord>(moduleUrl(id, 'restart'), post()),
  updateModule: (id: string, image?: string) =>
    req<ModuleRecord>(moduleUrl(id, 'update'), post(image ? { image } : {})),
  getModuleUpdates: () => req<UpdateSettingsState>('/api/modules/updates'),
  setAutoUpdateCheck: (auto_check_enabled: boolean) =>
    req<UpdateSettingsState>('/api/modules/updates/settings', {
      method: 'PUT',
      body: JSON.stringify({ auto_check_enabled }),
    }),
  checkModuleUpdates: () => req<UpdateCheckReport>('/api/modules/check-updates', post()),
  updateAllModules: (module_ids?: string[], force = false) =>
    req<{ updated: number; failed: number; results: ModuleUpdateResult[] }>(
      '/api/modules/update-all',
      post({ ...(module_ids?.length ? { module_ids } : {}), force }),
    ),
  moduleConfig: (id: string) => req<ModuleConfig>(moduleUrl(id, 'config')),
  /** A string sets a variable, `null` removes it. Core recreates the container on the image it already runs. */
  updateModuleConfig: (id: string, env: Record<string, string | null>) =>
    req<ModuleRecord>(moduleUrl(id, 'config'), { method: 'PUT', body: JSON.stringify({ env }) }),
  moduleLogs: (id: string, tail = 120) =>
    req<{ module_id: string; logs: string }>(moduleUrl(id, 'logs') + '?tail=' + encodeURIComponent(tail)),
  uninstallModule: (id: string, purgeData = false) =>
    req<ModuleRecord>(moduleUrl(id, 'container') + (purgeData ? '?purge_data=true' : ''), { method: 'DELETE' }),

  listApprovals: () => req<{ approvals: ApprovalItem[] }>('/api/approvals'),
  resolveApproval: (id: string, decision: 'approved' | 'rejected') =>
    req(`/api/approvals/${encodeURIComponent(id)}/resolve`, post({ decision })),
};
