import { req } from './api';

export const providers = {
  gemini: { label: 'Gemini', model: 'gemini-2.5-flash' },
  claude: { label: 'Claude', model: 'claude-sonnet-4-6' },
  openai: { label: 'OpenAI', model: 'gpt-5.4' },
  openai_compat: { label: 'Custom', model: '' },
};
export type Provider = keyof typeof providers;
export const providerIDs = Object.keys(providers) as Provider[];
export type Model = { provider: Provider; model: string };
export type Settings = Model & {
  base_url: string;
  configured?: Partial<Record<Provider, boolean>>;
  require_approval_for_metadata: boolean;
};
export type Args = Record<string, string | boolean | string[]>;
export type Consent = {
  id: string;
  message_id: string;
  module_id: string;
  tool_name: string;
  privacy_badge: string;
  privacy_mode: string;
  summary_text: string;
  preview_payload: unknown;
  arguments: Args;
  editable_fields: string[];
  payload_sha256: string;
  status: 'pending' | 'approved' | 'denied' | 'expired';
  expires_at: string;
  redaction_map_ref?: string;
  rehydration_endpoint?: string;
};
export type Conversation = Model & {
  id: string;
  title: string;
  pending: number;
  messages?: {
    id: string;
    role: 'user' | 'assistant' | 'tool';
    content: string;
    created_at: string;
    tool_calls?: { id: string; name: string }[];
  }[];
  consents?: Consent[];
};

const root = '/api/assistant/';
const chats = root + 'conversations';
function post<T>(url: string, body?: unknown) {
  return req<T>(url, { method: 'POST', body: JSON.stringify(body) });
}
export const assistant = {
  settings: () => req<Settings>(root + 'settings'),
  save: (settings: Settings, api_keys: Partial<Record<Provider, string | null>>) =>
    req<Settings>(root + 'settings', {
      method: 'PUT',
      body: JSON.stringify({ ...settings, configured: undefined, api_keys }),
    }),
  list: () => req<{ conversations: Conversation[] }>(chats),
  get: (id: string) => req<Conversation>(chats + '/' + encodeURIComponent(id)),
  create: ({ provider, model }: Model) => post<Conversation>(chats, { provider, model }),
  remove: (id: string) => req(chats + '/' + encodeURIComponent(id), { method: 'DELETE' }),
  send: (id: string, content: string) =>
    post<Conversation>(chats + '/' + encodeURIComponent(id) + '/messages', { content }),
  resolve: (c: Consent, approve: boolean, edits?: Args) =>
    post<Conversation>(
      root + 'consents/' + encodeURIComponent(c.id) + (approve ? '/approve' : '/deny'),
      approve ? { payload_sha256: c.payload_sha256, edited_args: edits ?? null } : undefined,
    ),
};

export async function localNames(c: Consent) {
  if (!c.rehydration_endpoint || !c.redaction_map_ref || c.status !== 'approved')
    throw Error('Keine Referenzen verfügbar.');
  const url = new URL(c.rehydration_endpoint, location.origin);
  const prefix = '/m/' + c.module_id + '/';
  if (url.pathname === '/pseudonyms/resolve') url.pathname = prefix + 'pseudonyms/resolve';
  if (url.origin !== location.origin || !url.pathname.startsWith(prefix) || /%|\\/.test(url.pathname))
    throw Error('Ungültiger lokaler Pfad.');
  url.searchParams.set('redaction_map_ref', c.redaction_map_ref);
  const data = await req<Record<string, unknown>>(url.pathname + url.search, { redirect: 'error' });
  return Object.fromEntries(
    Object.entries(data.mapping ?? data.map ?? data).filter(
      ([key, value]) => /^[A-Z][A-Z_]*_[A-Z0-9]+$/.test(key) && typeof value === 'string',
    ),
  ) as Record<string, string>;
}
