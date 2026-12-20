import type { MailMessage, SearchResult } from './api';

export const paths = {
  Core: '/',
  Mail: '/mail',
  Calendar: '/calendar',
  Approvals: '/approvals',
  Modules: '/modules',
};
export type Page = keyof typeof paths;
export const pageFor = (path: string) =>
  (Object.keys(paths) as Page[]).find((p) => paths[p] === path) ?? 'Core';

export function searchTarget(hit: SearchResult): { page: Page; id: string; date?: string } {
  const match = /^homecore:\/\/(mail\/msg|calendar\/event)\/([\w-]{1,128})$/.exec(hit.deep_link);
  const module = match ? 'core.' + match[1].split('/')[0] : hit.module_id;
  return {
    page: module === 'core.mail' ? 'Mail' : module === 'core.calendar' ? 'Calendar' : 'Core',
    id: match?.[2] ?? hit.item_id,
    date: hit.timestamp,
  };
}

export function replyRecipients(message: MailMessage, all: boolean) {
  if (!all) return { to: [message.from_addr], cc: [] };
  const seen = new Set([message.account_email.toLowerCase()]);
  const unique = (address: string) => {
    const key = address.trim().toLowerCase();
    if (!key || seen.has(key)) return false;
    seen.add(key);
    return true;
  };
  const to = [message.from_addr, ...(message.to_addrs ?? [])].filter(unique);
  const cc = (message.cc_addrs ?? []).filter(unique);
  return { to, cc };
}

export const providerLabel = (provider?: string) =>
  provider === 'ollama' ? 'Ollama (Local)' : provider === 'openai' ? 'OpenAI (Cloud)' : 'LLM Sorter';

export type Domain = 'mail' | 'approvals' | 'manifest' | 'calendar';
function eventDomain(event: unknown): Domain | undefined {
  if (typeof event !== 'string') return;
  if (event === 'module.lifecycle') return 'manifest';
  if (event.startsWith('mail.')) return 'mail';
  if (event.startsWith('approvals.')) return 'approvals';
  if (event.startsWith('calendar.')) return 'calendar';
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
