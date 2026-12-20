import { useEffect, useState } from 'react';
import {
  Archive,
  ArrowLeft,
  Inbox,
  Mail,
  MailOpen,
  Paperclip,
  PenLine,
  Plus,
  RefreshCw,
  Reply,
  Search,
  Send,
  Settings,
  SlidersHorizontal,
  Sparkles,
  Star,
  Trash2,
} from 'lucide-react';
import { api, type Enrichment, type MailAccount, type MailMessage } from '../api';
import { providerLabel } from '../client';
import { hue } from '../skin';
import { Appointment, Hit, Sheet, tone, useAction, useResource } from './shared';
import { Composer } from './Composer';

const folders = { Inbox, Starred: Star, Archived: Archive, Sent: Send, All: Mail };
type Props = {
  accounts: MailAccount[];
  accountsError?: string;
  rev: number;
  refresh: () => void;
  initial?: string;
};
const time = (s: string) =>
  new Date(s).toLocaleString(undefined, {
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });
const sender = (m: MailMessage) => m.from_name || m.from_addr;
function Avatar({ m, color }: { m: MailMessage; color: string }) {
  return (
    <span className="avatar" style={tone(color)}>
      {sender(m).slice(0, 2).toUpperCase()}
    </span>
  );
}
function Address({ m, q, color }: { m: MailMessage; q: string; color: string }) {
  return (
    <span className="chip address" style={tone(color)}>
      <span className="to">To:</span>
      <Hit text={m.folder === 'SENT' ? m.to_addrs?.join(', ') : m.account_email} q={q} />
    </span>
  );
}

export function InboxView({ accounts, accountsError, rev, refresh, initial }: Props) {
  const [folder, setFolder] = useState<keyof typeof folders>(initial ? 'All' : 'Inbox');
  const [account, setAccount] = useState('');
  const [query, setQuery] = useState('');
  const [selected, select] = useState(initial);
  const [reply, setReply] = useState<MailMessage>();
  const [dialog, show] = useState<'new' | 'reply' | 'all' | 'add' | 'settings' | 'filters'>();
  const [sent, setSent] = useState(false);
  const { busy, run, error } = useAction();
  const q = query.trim();
  const params = { q, view: folder.toLowerCase(), account_id: account };
  const list = useResource(
    JSON.stringify(params),
    (signal) => api.mail.listMessages(params, signal),
    rev,
    q ? 180 : 0,
  );
  const detail = useResource(
    selected ?? '',
    () => (selected ? api.mail.getMessage(selected) : Promise.resolve(undefined)),
    rev,
  );
  const m = detail.data;
  const color = (id: string) =>
    hue(
      Math.max(
        0,
        accounts.findIndex((a) => a.id === id),
      ),
    );
  const patch = (id: string, fields: Partial<MailMessage> & { is_deleted?: boolean }, leave = false) =>
    run(async () => {
      await api.mail.patchMessage(id, fields);
      if (leave) select(undefined);
      refresh();
    });
  const close = () => show(undefined);
  useEffect(() => {
    if (!sent) return;
    const timer = setTimeout(() => setSent(false), 3000);
    return () => clearTimeout(timer);
  }, [sent]);
  const rail = (
    <div className="rail scroll">
      {(Object.keys(folders) as (keyof typeof folders)[]).map((f) => {
        const Icon = folders[f];
        return (
          <button
            key={f}
            className={f === folder ? 'active' : ''}
            onClick={() => {
              setFolder(f);
              select(undefined);
              close();
            }}
          >
            <Icon />
            {f === 'Inbox' ? 'Unified Inbox' : f}
          </button>
        );
      })}
      <div className="label">Accounts · {accounts.length}</div>
      <button
        className={'account ' + (!account ? 'active' : '')}
        onClick={() => {
          setAccount('');
          select(undefined);
          close();
        }}
      >
        All accounts<small className="end">{accounts.reduce((n, a) => n + a.unread_count, 0)}</small>
      </button>
      {accounts.map((a) => (
        <button
          key={a.id}
          className={'account ' + (account === a.id ? 'active' : '')}
          title={a.last_error || a.email_address}
          onClick={() => {
            setAccount(a.id);
            select(undefined);
            close();
          }}
        >
          <span className="dot" style={tone(color(a.id))} />
          <span className="clip">{a.email_address}</span>
          <small className={'end ' + (!a.unread_count ? 'zero' : '')}>{a.unread_count}</small>
        </button>
      ))}
      <button className="link" onClick={() => show('add')}>
        <Plus />
        Add account
      </button>
      <button className="link" onClick={() => show('settings')}>
        <Settings />
        Manage accounts
      </button>
    </div>
  );
  const star = (msg: MailMessage) => (
    <button
      disabled={busy}
      className={'flag ' + (msg.is_starred ? 'star' : '')}
      aria-label="Star"
      aria-pressed={msg.is_starred}
      onClick={() => patch(msg.id, { is_starred: !msg.is_starred })}
    >
      <Star />
    </button>
  );
  return (
    <>
      <div className="bar row wrap">
        <button className="filters" aria-label="Filters" onClick={() => show('filters')}>
          <SlidersHorizontal />
        </button>
        <h1>{folder === 'Inbox' ? 'Unified Inbox' : folder}</h1>
        <div className="search grow">
          <Search />
          <input
            type="search"
            aria-label="Search mail"
            placeholder="Search subject, address or message…"
            value={query}
            onChange={(e) => {
              setQuery(e.target.value);
              select(undefined);
            }}
          />
        </div>
        <button title="Refresh" aria-label="Refresh" className="end" onClick={refresh}>
          <RefreshCw />
        </button>
        <button className="act-primary" onClick={() => show(accounts.length ? 'new' : 'add')}>
          <PenLine />
          Compose
        </button>
      </div>
      {error}
      {accountsError && <div className="error">Mail accounts unavailable · {accountsError}</div>}
      <div className={'mail grow ' + (selected ? 'reading' : '')}>
        {rail}
        <div className="list scroll">
          {list.error ? (
            <p className="pad">Mail offline · {list.error}</p>
          ) : !list.data ? (
            <p className="pad">Loading messages…</p>
          ) : (
            <>
              {q && (
                <div className="resultsCount" role="status">
                  {list.data.messages.length} {list.data.messages.length === 1 ? 'match' : 'matches'} for “{q}
                  ”
                </div>
              )}
              {!list.data.messages.length && (
                <div className="pad">
                  <p>{q ? 'No matching messages.' : 'No messages in this folder.'}</p>
                  {!accounts.length && (
                    <button className="act-secondary" onClick={() => show('add')}>
                      <Plus />
                      Add account
                    </button>
                  )}
                </div>
              )}
              {list.data.messages.map((msg) => (
                <div
                  key={msg.id}
                  className={
                    'msg ' + (msg.is_read ? '' : 'unread ') + (selected === msg.id ? 'selected' : '')
                  }
                >
                  <button
                    className="open"
                    aria-label={(msg.is_read ? '' : 'Unread · ') + sender(msg) + ' · ' + msg.subject}
                    onClick={() => {
                      select(msg.id);
                      if (!msg.is_read) patch(msg.id, { is_read: true });
                    }}
                  />
                  <Avatar m={msg} color={color(msg.account_id)} />
                  <div className="grow">
                    <div className="row">
                      {!msg.is_read && <span className="dot" />}
                      <span className="sender clip grow">
                        <Hit text={sender(msg)} q={q} />
                      </span>
                      {msg.has_attachments && <Paperclip />}
                      <time>{time(msg.received_at)}</time>
                      {star(msg)}
                    </div>
                    <div className="preview">
                      <span className="clip subject">
                        <Hit text={msg.subject || '(No subject)'} q={q} />
                      </span>
                      <small className="clip">
                        <Hit text={msg.snippet} q={q} />
                      </small>
                    </div>
                    <div className="row tags between">
                      <Address m={msg} q={q} color={color(msg.account_id)} />
                      {msg.labels?.[0] && <small className="clip">{msg.labels[0]}</small>}
                    </div>
                  </div>
                </div>
              ))}
            </>
          )}
        </div>
        <article className="reader scroll" key={selected}>
          <div className="tools">
            {selected && (
              <button aria-label="Back to messages" onClick={() => select(undefined)}>
                <ArrowLeft />
              </button>
            )}
            {m && (
              <>
                <button disabled={busy} onClick={() => patch(m.id, { is_archived: !m.is_archived }, true)}>
                  <Archive />
                  {m.is_archived ? 'Restore' : 'Archive'}
                </button>
                <button disabled={busy} onClick={() => patch(m.id, { is_read: !m.is_read })}>
                  <MailOpen />
                  {m.is_read ? 'Mark unread' : 'Mark read'}
                </button>
                <button
                  disabled={busy}
                  aria-label="Delete"
                  className="act-danger-mild"
                  onClick={() => {
                    if (confirm('Delete this message?')) patch(m.id, { is_deleted: true }, true);
                  }}
                >
                  <Trash2 />
                </button>
                <span className="end">{star(m)}</span>
                <button
                  className="act-primary"
                  onClick={() => {
                    setReply(m);
                    show('reply');
                  }}
                >
                  <Reply />
                  Reply
                </button>
                <button
                  className="act-secondary"
                  onClick={() => {
                    setReply(m);
                    show('all');
                  }}
                >
                  Reply all
                </button>
              </>
            )}
          </div>
          {!m ? (
            <p className="pad">
              {detail.error || (selected ? 'Loading message…' : 'Select a message to read.')}
            </p>
          ) : (
            <>
              <h2>
                <Hit text={m.subject || '(No subject)'} q={q} />
              </h2>
              <div className="row heading">
                <Avatar m={m} color={color(m.account_id)} />
                <div className="grow">
                  <b>
                    <Hit text={sender(m)} q={q} />
                  </b>
                  <small className="clip">
                    <Hit text={m.from_addr} q={q} />
                  </small>
                </div>
                <small>{time(m.received_at)}</small>
              </div>
              <Address m={m} color={color(m.account_id)} q={q} />
              {m.cc_addrs?.length ? <small className="clip">Cc · {m.cc_addrs.join(', ')}</small> : null}
              {m.auth_results && (
                <small>
                  {(['spf', 'dkim', 'dmarc'] as const)
                    .map((key) => {
                      const value = m.auth_results?.[key];
                      return (
                        key.toUpperCase() +
                        ' ' +
                        (value === true ? 'pass' : value === false ? 'fail' : value || 'unknown')
                      );
                    })
                    .join(' · ')}
                </small>
              )}
              {m.folder !== 'SENT' && <EnrichmentCard key={m.id} message={m} />}
              <div className="body">
                <Hit text={m.body_plain || m.snippet} q={q} />
              </div>
            </>
          )}
        </article>
      </div>
      {dialog === 'filters' && (
        <Sheet title="Folders & accounts" close={close}>
          {rail}
        </Sheet>
      )}
      {dialog === 'add' && <AddAccount close={close} refresh={refresh} />}
      {dialog === 'settings' && (
        <Sheet title="Manage accounts" close={close}>
          {error}
          {accounts.map((a) => (
            <div className="line" key={a.id}>
              <b>{a.email_address}</b>
              <p>{a.last_error || a.sync_mode}</p>
              <div className="row">
                <button
                  className="act-secondary"
                  disabled={busy}
                  onClick={() =>
                    run(async () => {
                      await api.mail.syncAccount(a.id);
                      refresh();
                    })
                  }
                >
                  Sync now
                </button>
                <button
                  className="act-danger-destructive"
                  disabled={busy}
                  onClick={() => {
                    if (confirm('Remove ' + a.email_address + ' and its local messages?'))
                      run(async () => {
                        await api.mail.deleteAccount(a.id);
                        setAccount('');
                        select(undefined);
                        refresh();
                      });
                  }}
                >
                  Remove
                </button>
              </div>
            </div>
          ))}
          <button className="link" onClick={() => show('add')}>
            Add account
          </button>
        </Sheet>
      )}
      {(dialog === 'new' || dialog === 'reply' || dialog === 'all') && (
        <Composer
          accounts={accounts.filter((a) => a.enabled)}
          account={account}
          reply={dialog === 'new' ? undefined : reply}
          replyAll={dialog === 'all'}
          close={close}
          sent={() => {
            setSent(true);
            refresh();
            close();
          }}
        />
      )}
      {sent && (
        <div role="status" id="toast">
          Message sent
        </div>
      )}
    </>
  );
}

function EnrichmentCard({ message }: { message: MailMessage }) {
  const [result, set] = useState<Enrichment>();
  const { run, busy, error } = useAction();
  const data = result ?? message.enrichment;
  return (
    <section className="llm">
      <div className="row purple">
        <Sparkles />
        <b>
          {providerLabel(data?.provider)}
          {data?.model && ` · ${data.model}`}
        </b>
        {data?.category && (
          <span className="chip end" style={tone('var(--ai)')}>
            {data.category}
          </span>
        )}
      </div>
      {data?.possible_prompt_injection ? (
        <p className="review">Possible prompt injection. Review this message carefully.</p>
      ) : data ? (
        <>
          <p>{data.summary}</p>
          {data.extracted?.appointment && <Appointment payload={data.extracted.appointment} />}
          {data.extracted?.tracking_number && (
            <code>
              {data.extracted.carrier} {data.extracted.tracking_number}
            </code>
          )}
          {data.extracted?.invoice_amount != null && <small>Amount · {data.extracted.invoice_amount}</small>}
        </>
      ) : (
        <p>No enrichment yet.</p>
      )}
      {error}
      <button
        className="link"
        disabled={busy}
        onClick={() => run(async () => set(await api.classify(message)))}
      >
        {busy ? 'Analyzing…' : 'Re-analyze'}
      </button>
    </section>
  );
}

function AddAccount({ close, refresh }: { close: () => void; refresh: () => void }) {
  const [gmail, set] = useState(true);
  const { busy, error, run } = useAction();
  return (
    <Sheet title="Add account" close={close}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const f = Object.fromEntries(new FormData(e.currentTarget));
          run(async () => {
            await api.mail.createAccount({
              ...f,
              imap_port: Number(f.imap_port || 993),
              smtp_port: Number(f.smtp_port || 465),
            });
            refresh();
            close();
          });
        }}
      >
        <label>
          Provider
          <select name="provider" onChange={(e) => set(e.target.value === 'gmail')}>
            <option value="gmail">Gmail</option>
            <option value="custom">Custom IMAP / SMTP</option>
          </select>
        </label>
        <label>
          Email address
          <input name="email_address" type="email" required />
        </label>
        <label>
          Display name
          <input name="label" />
        </label>
        {!gmail && (
          <>
            <label>
              Username
              <input name="username" placeholder="Defaults to email address" />
            </label>
            {['imap', 'smtp'].map((p) => (
              <div key={p} className="row">
                <label className="grow">
                  {p.toUpperCase()} host
                  <input required name={p + '_host'} />
                </label>
                <label>
                  Port
                  <input
                    type="number"
                    min={1}
                    max={65535}
                    name={p + '_port'}
                    defaultValue={p === 'imap' ? 993 : 465}
                    required
                  />
                </label>
              </div>
            ))}
          </>
        )}
        <label>
          App password
          <input type="password" autoComplete="new-password" name="password" required />
        </label>
        <label>
          Sync mode
          <select name="sync_mode">
            <option value="two_way">Two-way</option>
            <option value="pull_only">One-way</option>
          </select>
        </label>
        {error}
        <button className="act-primary" disabled={busy}>
          Add account
        </button>
      </form>
    </Sheet>
  );
}
