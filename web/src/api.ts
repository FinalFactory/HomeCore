export interface User {
  id: string;
  username: string;
  display_name: string;
  role: string;
}

export interface AuthStatus {
  needs_setup: boolean;
  authenticated: boolean;
  user?: User;
}

export interface ModuleRecord {
  id: string;
  name: string;
  version: string;
  description: string;
  status: string;
  endpoint: string;
  healthy: boolean;
  manifest: {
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
  message_id_hdr?: string;
}

export interface ApprovalItem {
  id: string;
  module_id: string;
  title: string;
  description: string;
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

  uiManifest: () => req<{ app_name: string; nav: NavEntry[]; modules: ModuleRecord[] }>('/api/ui/manifest'),
  listModules: () => req<{ docker_available: boolean; modules: ModuleRecord[] }>('/api/modules'),
  approveModule: (id: string) => req<ModuleRecord>(`/api/modules/${encodeURIComponent(id)}/approve`, { method: 'POST' }),

  listApprovals: () => req<{ approvals: ApprovalItem[] }>('/api/approvals'),
  resolveApproval: (id: string, decision: 'approved' | 'rejected') =>
    req(`/api/approvals/${encodeURIComponent(id)}/resolve`, { method: 'POST', body: JSON.stringify({ decision }) }),

  mail: {
    listAccounts: () => req<{ accounts: MailAccount[] }>('/m/core.mail/accounts'),
    createAccount: (body: Record<string, unknown>) =>
      req('/m/core.mail/accounts', { method: 'POST', body: JSON.stringify(body) }),
    deleteAccount: (id: string) =>
      req(`/m/core.mail/accounts/${encodeURIComponent(id)}`, { method: 'DELETE' }),
    syncAccount: (id: string) =>
      req(`/m/core.mail/accounts/${encodeURIComponent(id)}/sync`, { method: 'POST' }),
    listMessages: (params: { q?: string; account_id?: string; view?: string }) => {
      const qs = new URLSearchParams();
      if (params.q) qs.set('q', params.q);
      if (params.account_id) qs.set('account_id', params.account_id);
      if (params.view) qs.set('view', params.view);
      return req<{ messages: MailMessage[]; query: string }>(`/m/core.mail/messages?${qs.toString()}`);
    },
    getMessage: (id: string) => req<MailMessage>(`/m/core.mail/messages/${encodeURIComponent(id)}`),
    patchMessage: (id: string, body: Record<string, unknown>) =>
      req(`/m/core.mail/messages/${encodeURIComponent(id)}`, { method: 'PATCH', body: JSON.stringify(body) }),
    send: (body: { account_id: string; to: string[]; subject: string; body_plain: string; in_reply_to?: string }) =>
      req('/m/core.mail/send', { method: 'POST', body: JSON.stringify(body) }),
  },
};
