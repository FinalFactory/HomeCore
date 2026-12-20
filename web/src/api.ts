import type { SkinManifest, Scheme } from './skin';

export interface ActiveSkin {
  active_skin: SkinManifest;
  active_scheme: Scheme;
}
export interface Manifest extends ActiveSkin {
  app_name: string;
  docker_available?: boolean;
  docker_error?: string;
  nav: NavEntry[];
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
export interface CalendarEvent {
  id: string;
  title: string;
  start_iso: string;
  end_iso: string;
  location?: string;
  description?: string;
}
export interface Enrichment {
  provider?: string;
  model?: string;
  category?: string;
  summary?: string;
  possible_prompt_injection?: boolean;
  extracted?: {
    appointment?: Omit<CalendarEvent, 'id'>;
    tracking_number?: string;
    carrier?: string;
    invoice_amount?: number;
  };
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
  state: string;
  status: string;
}

export interface ModuleRecord {
  id: string;
  name: string;
  version: string;
  description: string;
  manifest_sha256?: string;
  status: string;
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
    permissions: {
      api?: string[];
      events?: { subscribe?: string[]; publish?: string[] };
      network?: { egress?: { description: string; ports?: number[] }[] };
      secrets?: string[];
    };
  };
  pending_permissions?: {
    added_api?: string[];
    added_subscribe?: string[];
    added_publish?: string[];
    added_secrets?: string[];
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

export interface MailAccount {
  id: string;
  label: string;
  email_address: string;
  color: string;
  provider: string;
  supports_bcc?: boolean;
  imap_host: string;
  imap_port: number;
  smtp_host: string;
  smtp_port: number;
  username: string;
  sync_mode: string;
  enabled: boolean;
  last_sync_at?: string;
  last_error: string;
  unread_count: number;
}

export interface MailMessage {
  id: string;
  account_id: string;
  account_email: string;
  account_color: string;
  folder: string;
  from_addr: string;
  from_name: string;
  to_addrs: string[];
  subject: string;
  snippet: string;
  is_read: boolean;
  is_starred: boolean;
  is_archived: boolean;
  labels: string[];
  has_attachments: boolean;
  received_at: string;
  body_plain?: string;
  body_html?: string;
  cc_addrs?: string[];
  auth_results?: Partial<Record<'spf' | 'dkim' | 'dmarc', string | boolean>>;
  enrichment?: Enrichment;
  message_id_hdr?: string;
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

async function req<T>(url: string, init?: RequestInit): Promise<T> {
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

export const api = {
  authStatus: () => req<AuthStatus>('/api/auth/status'),
  setup: (body: { username: string; display_name: string; password: string }) =>
    req<{ user: User; token: string }>('/api/auth/setup', { method: 'POST', body: JSON.stringify(body) }),
  login: (body: { username: string; password: string; device_name?: string }) =>
    req<{ user: User; token: string }>('/api/auth/login', { method: 'POST', body: JSON.stringify(body) }),
  logout: () => req('/api/auth/logout', { method: 'POST' }),

  passkeySetupBegin: (display_name: string) =>
    req<{ challenge_id: string; options: { publicKey: any } }>('/api/auth/passkey/setup/begin', {
      method: 'POST',
      body: JSON.stringify({ display_name }),
    }),
  passkeySetupFinish: (body: { challenge_id: string; name: string; credential: Record<string, unknown> }) =>
    req<{ user: User; token: string }>('/api/auth/passkey/setup/finish', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  passkeyLoginBegin: () =>
    req<{ challenge_id: string; options: { publicKey: any } }>('/api/auth/passkey/login/begin', {
      method: 'POST',
    }),
  passkeyLoginFinish: (body: { challenge_id: string; device_name?: string; credential: Record<string, unknown> }) =>
    req<{ user: User; token: string }>('/api/auth/passkey/login/finish', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  recoveryBegin: (token: string) =>
    req<{ challenge_id: string; user: User; options: { publicKey: any } }>('/api/auth/recovery/begin', {
      method: 'POST',
      body: JSON.stringify({ token }),
    }),
  recoveryFinish: (body: {
    token: string;
    challenge_id: string;
    name: string;
    clear_existing: boolean;
    credential: Record<string, unknown>;
  }) =>
    req<{ user: User; token: string }>('/api/auth/recovery/finish', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  listPasskeys: () => req<{ passkeys: PasskeyInfo[]; has_password: boolean }>('/api/auth/passkeys'),
  addPasskeyBegin: () =>
    req<{ challenge_id: string; options: { publicKey: any } }>('/api/auth/passkeys/register/begin', {
      method: 'POST',
    }),
  addPasskeyFinish: (body: { challenge_id: string; name: string; credential: Record<string, unknown> }) =>
    req<PasskeyInfo>('/api/auth/passkeys/register/finish', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  deletePasskey: (id: string) =>
    req('/api/auth/passkeys/' + encodeURIComponent(id), { method: 'DELETE' }),
  setPassword: (body: { current_password?: string; new_password: string }) =>
    req('/api/auth/password', { method: 'PUT', body: JSON.stringify(body) }),
  listUsers: () => req<{ users: UserSummary[] }>('/api/users'),
  createUser: (body: { username: string; display_name: string; password: string; role: string }) =>
    req<{ user: User }>('/api/users', { method: 'POST', body: JSON.stringify(body) }),
  deleteUser: (id: string) => req('/api/users/' + encodeURIComponent(id), { method: 'DELETE' }),

  uiManifest: () => req<Manifest>('/api/ui/manifest'),
  skins: () => req<ActiveSkin & { skins: SkinManifest[] }>('/api/skins'),
  activate: (skin_id: string, scheme: Scheme) =>
    req<ActiveSkin>('/api/skins/active', { method: 'PUT', body: JSON.stringify({ skin_id, scheme }) }),
  search: (q: string, signal: AbortSignal) =>
    req<{ results: SearchResult[] }>('/api/search?q=' + encodeURIComponent(q), { signal }),
  network: () => req<{ state: string; url?: string }>('/m/core.tailscale/status'),
  events: (from: Date, to: Date, signal?: AbortSignal) =>
    req<{ events: CalendarEvent[] }>(
      '/m/core.calendar/events?' + new URLSearchParams({ from: from.toISOString(), to: to.toISOString() }),
      { signal },
    ),
  addEvent: (body: Omit<CalendarEvent, 'id'>) =>
    req('/m/core.calendar/events', { method: 'POST', body: JSON.stringify(body) }),
  classify: (m: MailMessage) =>
    req<Enrichment>('/m/core.llm-sorter/classify', {
      method: 'POST',
      body: JSON.stringify({ subject: m.subject, body: m.body_plain || m.snippet }),
    }),
  listModules: () =>
    req<{ docker_available: boolean; docker_error?: string; modules: ModuleRecord[] }>('/api/modules'),
  registerModule: (manifest_yaml: string, endpoint?: string) =>
    req<ModuleRecord>('/api/modules/register', {
      method: 'POST',
      body: JSON.stringify({ manifest_yaml, endpoint: endpoint || '' }),
    }),
  approveModule: (id: string, manifest_sha256?: string) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify(manifest_sha256 ? { manifest_sha256 } : {}),
    }),
  installModule: (
    id: string,
    body?: { manifest_sha256?: string; image?: string; env?: Record<string, string>; pull_always?: boolean },
  ) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/install`, {
      method: 'POST',
      body: JSON.stringify(body ?? {}),
    }),
  startModule: (id: string) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/start`, { method: 'POST' }),
  stopModule: (id: string) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/stop`, { method: 'POST' }),
  restartModule: (id: string) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/restart`, { method: 'POST' }),
  updateModule: (id: string, image?: string) =>
    req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/update`, {
      method: 'POST',
      body: JSON.stringify(image ? { image } : {}),
    }),
  uninstallModule: (id: string, purgeData = false) =>
    req<ModuleRecord>(
      `/api/modules/${encodeURIComponent(id)}/container${purgeData ? '?purge_data=true' : ''}`,
      { method: 'DELETE' },
    ),

  listApprovals: () => req<{ approvals: ApprovalItem[] }>('/api/approvals'),
  resolveApproval: (id: string, decision: 'approved' | 'rejected') =>
    req(`/api/approvals/${encodeURIComponent(id)}/resolve`, {
      method: 'POST',
      body: JSON.stringify({ decision }),
    }),

  mail: {
    listAccounts: () => req<{ accounts: MailAccount[] }>('/m/core.mail/accounts'),
    createAccount: (body: Record<string, unknown>) =>
      req('/m/core.mail/accounts', { method: 'POST', body: JSON.stringify(body) }),
    deleteAccount: (id: string) =>
      req(`/m/core.mail/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    syncAccount: (id: string) =>
      req(`/m/core.mail/accounts/${encodeURIComponent(id)}/sync`, { method: 'POST' }),
    listMessages: (params: { q?: string; account_id?: string; view?: string }, signal: AbortSignal) => {
      const qs = new URLSearchParams({ limit: '200' });
      if (params.q) qs.set('q', params.q);
      if (params.account_id) qs.set('account_id', params.account_id);
      if (params.view) qs.set('view', params.view);
      return req<{ messages: MailMessage[]; query: string }>(`/m/core.mail/messages?${qs.toString()}`, {
        signal,
      });
    },
    getMessage: (id: string) => req<MailMessage>(`/m/core.mail/messages/${encodeURIComponent(id)}`),
    patchMessage: (id: string, body: Record<string, unknown>) =>
      req(`/m/core.mail/messages/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(body) }),
    send: (body: {
      account_id: string;
      to: string[];
      cc: string[];
      bcc: string[];
      subject: string;
      body_plain: string;
      in_reply_to?: string;
    }) => req('/m/core.mail/send', { method: 'POST', body: JSON.stringify(body) }),
  },
};
