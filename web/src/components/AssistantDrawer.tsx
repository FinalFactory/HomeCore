import { Fragment, useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import {
  ArrowUp,
  Braces,
  CalendarDays,
  ChevronDown,
  Clock3,
  Landmark,
  LockKeyhole,
  Mail,
  Plus,
  Settings,
  Sparkles,
  Trash2,
  X,
} from 'lucide-react';
import {
  assistant,
  localNames,
  providerIDs,
  providers,
  type Model,
  type Consent,
  type Conversation,
} from '../assistant';
import { errorText, useResource } from './shared';
import { AssistantConsent } from './AssistantConsent';

function Reply({ text, names }: { text: string; names?: Record<string, string> }) {
  return (
    <p>
      {text.split(/\b([A-Z][A-Z_]*_[A-Z0-9]+)\b/g).map((part, i) =>
        i % 2 ? (
          <span key={i} className={'ref' + (names?.[part] ? ' resolved' : '')} title={part}>
            {names?.[part] ?? part}
          </span>
        ) : (
          part
        ),
      )}
    </p>
  );
}

export function AssistantDrawer({ admin, settings }: { admin: boolean; settings: () => void }) {
  const [open, show] = useState(false);
  const [rev, bump] = useState(0);
  const [id, select] = useState<string>();
  const [draft, write] = useState('');
  const [choice, choose] = useState<Model>();
  const [picker, pick] = useState(false);
  const [busy, wait] = useState(false);
  const [error, fail] = useState('');
  const [local, reveal] = useState<{ chat: string; card: string; names: Record<string, string> }>();
  const stream = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLTextAreaElement>(null);
  const toggle = useRef<HTMLButtonElement>(null);
  const panel = useRef<HTMLDialogElement>(null);
  const refresh = useCallback(() => bump((n) => n + 1), []);
  const list = useResource('conversations', assistant.list, rev);
  const chats = list.data?.conversations ?? [];
  const count = chats.reduce((n, c) => n + c.pending, 0);
  const current = id ?? chats.find((c) => c.pending)?.id ?? chats[0]?.id ?? '';
  const details = useResource(
    open ? current : '',
    async () => (open && current ? assistant.get(current) : undefined),
    rev,
  );
  const chat = details.data;
  const config = useResource('assistant-settings', assistant.settings, rev);
  const selection = chat ?? choice ?? config.data;
  const provider = selection?.provider ?? 'gemini';
  const label = providers[provider].label;
  const pending = chat?.consents?.some((c) => c.status === 'pending' && Date.parse(c.expires_at) > Date.now());
  const message = error || list.error || details.error || config.error;

  useEffect(() => {
    const event = (e: Event) => {
      if ((e as CustomEvent).detail === 'assistant.consent_required') refresh();
    };
    const prompt = (e: MessageEvent) => {
      if (
        e.origin !== location.origin ||
        e.data?.type !== 'homecore:open-assistant' ||
        typeof e.data.prompt !== 'string' ||
        !Array.from(document.querySelectorAll('iframe[src^="/m/"]')).some(
          (f) => (f as HTMLIFrameElement).contentWindow === e.source,
        )
      )
        return;
      show(true);
      write(e.data.prompt.slice(0, 16000));
      refresh();
      requestAnimationFrame(() => input.current?.focus());
    };
    window.addEventListener('message', prompt);
    window.addEventListener('homecore:ws-event', event);
    window.addEventListener('homecore:assistant-settings', refresh);
    window.addEventListener('focus', refresh);
    return () => {
      window.removeEventListener('message', prompt);
      window.removeEventListener('homecore:ws-event', event);
      window.removeEventListener('homecore:assistant-settings', refresh);
      window.removeEventListener('focus', refresh);
    };
  }, [refresh]);
  useEffect(() => {
    if (!count) return;
    const timer = setInterval(refresh, 15000);
    return () => clearInterval(timer);
  }, [count, refresh]);
  useEffect(() => {
    const dialog = panel.current;
    if (!open || !dialog) return;
    const mobile = matchMedia('(max-width: 760px)');
    function display() {
      dialog!.close();
      if (mobile.matches) dialog!.showModal();
      else dialog!.show();
    }
    display();
    const escape = (e: KeyboardEvent) => {
      if (e.key === 'Escape') close();
    };
    mobile.addEventListener('change', display);
    window.addEventListener('keydown', escape);
    return () => {
      mobile.removeEventListener('change', display);
      window.removeEventListener('keydown', escape);
      dialog.close();
    };
  }, [open]);
  useEffect(() => {
    const el = stream.current;
    if (el) el.scrollTop = el.scrollHeight;
  }, [open, chat?.id, chat?.messages?.length, chat?.pending, busy]);

  function close() {
    show(false);
    reveal(undefined);
    pick(false);
    toggle.current?.focus();
  }
  function switchChat(next: string) {
    select(next);
    choose(undefined);
    reveal(undefined);
    pick(false);
    fail('');
    write('');
  }
  async function run(work: () => Promise<void>) {
    if (busy) return;
    wait(true);
    fail('');
    try {
      await work();
    } catch (e) {
      fail(errorText(e));
    } finally {
      wait(false);
      refresh();
    }
  }
  function send() {
    if (!selection || !draft.trim() || pending || busy || !selection.model || (current && !chat)) return;
    void run(async () => {
      const session = chat ?? (await assistant.create(selection));
      select(session.id);
      const text = draft;
      write('');
      await assistant.send(session.id, text);
    });
  }
  function resolveNames(c: Consent, conversation: Conversation) {
    if (local?.card === c.id) {
      reveal(undefined);
      return;
    }
    void run(async () => {
      const names = await localNames(c);
      if (panel.current?.open) reveal({ chat: conversation.id, card: c.id, names });
    });
  }
  return (
    <>
      <button
        className="aiToggle"
        ref={toggle}
        aria-label={'AI Chat · ' + count + ' offene Freigaben'}
        aria-expanded={open}
        aria-controls="assistant"
        onClick={() => {
          if (open) close();
          else {
            show(true);
            refresh();
          }
        }}
      >
        <Sparkles />
        <span>AI Chat</span>
        {count > 0 && <b>{count}</b>}
      </button>
      {open &&
        createPortal(
          <dialog className="aiDrawer" id="assistant" ref={panel} aria-label="KI-Assistent" onCancel={close}>
            <div className="sheetGrip" />
            <div className="chatHead">
              <div className="row">
                <select
                  className="convoBtn grow"
                  aria-label="Unterhaltungen"
                  value={current}
                  disabled={busy}
                  onChange={(e) => switchChat(e.target.value)}
                >
                  <option value="">Neue Unterhaltung</option>
                  {chats.map((c) => (
                    <option key={c.id} value={c.id}>
                      {c.pending ? '● ' : ''}
                      {c.title} · {providers[c.provider].label}
                    </option>
                  ))}
                </select>
                <button className="iconBtn" title="Neue Unterhaltung" disabled={busy} onClick={() => switchChat('')}>
                  <Plus />
                </button>
                {chat && (
                  <button
                    className="iconBtn danger"
                    title="Unterhaltung löschen"
                    disabled={busy}
                    onClick={() => {
                      if (confirm('Unterhaltung und Freigaben löschen?'))
                        void run(async () => {
                          await assistant.remove(chat.id);
                          switchChat('');
                        });
                    }}
                  >
                    <Trash2 />
                  </button>
                )}
                {admin && (
                  <button
                    className="iconBtn"
                    title="Assistent-Einstellungen"
                    onClick={() => {
                      close();
                      settings();
                    }}
                  >
                    <Settings />
                  </button>
                )}
                <button className="iconBtn" title="Assistent schließen" onClick={close}>
                  <X />
                </button>
              </div>
              <div className="row">
                <button
                  className="provPill"
                  aria-expanded={picker}
                  disabled={busy || (!!current && !chat)}
                  onClick={() => pick(!picker)}
                >
                  <Sparkles />
                  <b>{label}</b>
                  <span className="model">{selection?.model}</span>
                  <ChevronDown />
                </button>
                {count > 0 && (
                  <button
                    className="pendingPill"
                    disabled={busy}
                    onClick={() => {
                      if (pending)
                        stream.current?.querySelector('[data-state="pending"]')?.scrollIntoView({ block: 'center' });
                      else switchChat(chats.find((c) => c.pending)!.id);
                    }}
                  >
                    <Clock3 />
                    {count} offen
                  </button>
                )}
              </div>
              {picker && (
                <div className="aiPicker">
                  {chat && (
                    <small>
                      Ein Modellwechsel startet eine neue Unterhaltung. Der bisherige Verlauf bleibt beim gewählten
                      Anbieter.
                    </small>
                  )}
                  <div className="row wrap">
                    {providerIDs.map((p) => (
                      <button
                        key={p}
                        aria-pressed={p === provider}
                        className="act-secondary"
                        disabled={busy}
                        onClick={() => {
                          select('');
                          reveal(undefined);
                          choose({
                            provider: p,
                            model: p === config.data?.provider ? config.data.model : providers[p].model,
                          });
                        }}
                      >
                        {providers[p].label}
                      </button>
                    ))}
                  </div>
                  <label>
                    Modell
                    <input
                      value={selection?.model ?? ''}
                      disabled={busy}
                      onChange={(e) => {
                        select('');
                        reveal(undefined);
                        choose({ provider, model: e.target.value });
                      }}
                    />
                  </label>
                </div>
              )}
            </div>
            <div className="stream" ref={stream} aria-live="polite">
              {!current && (
                <div className="aiEmpty">
                  <Sparkles />
                  <h2>Wobei kann ich helfen?</h2>
                  <small>Sensible Daten und Aktionen gibst du einzeln frei.</small>
                  <div className="suggest">
                    {[
                      [<Mail />, 'Suche die letzte E-Mail zur Auszahlung.'],
                      [<CalendarDays />, 'Was steht morgen im Kalender?'],
                      [<Landmark />, 'Prüfe meine Buchführung für das letzte Quartal.'],
                    ].map(([icon, text]) => (
                      <button
                        key={String(text)}
                        disabled={busy}
                        onClick={() => {
                          write(String(text));
                          input.current?.focus();
                        }}
                      >
                        {icon}
                        {text}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              {chat &&
                chat.messages?.map((m, i, items) =>
                  m.role === 'tool' ? null : (
                    <Fragment key={m.id}>
                      {(!i ||
                        new Date(items[i - 1].created_at).toDateString() !== new Date(m.created_at).toDateString()) && (
                        <div className="day">
                          {new Date(m.created_at).toLocaleDateString('de-DE', {
                            day: 'numeric',
                            month: 'long',
                            year: 'numeric',
                          })}
                        </div>
                      )}
                      {m.role === 'user' ? (
                        <div className="msg user">{m.content}</div>
                      ) : (
                        <div className="msg bot">
                          <span className="botAv">
                            <Sparkles />
                          </span>
                          <div className="botBody">
                            <div className="who">
                              <b>{label}</b>
                              {new Date(m.created_at).toLocaleTimeString('de-DE', {
                                hour: '2-digit',
                                minute: '2-digit',
                              })}
                            </div>
                            {m.content && (
                              <Reply text={m.content} names={local?.chat === chat.id ? local.names : undefined} />
                            )}
                            {m.tool_calls?.map((call) => (
                              <div key={call.id} className="trace">
                                <Braces />
                                <code>{call.name}</code>
                              </div>
                            ))}
                          </div>
                        </div>
                      )}
                      {chat.consents
                        ?.filter((c) => c.message_id === m.id)
                        .map((c) => (
                          <AssistantConsent
                            key={c.id}
                            card={c}
                            provider={label}
                            busy={busy}
                            resolve={(approve, edits) =>
                              void run(async () => {
                                await assistant.resolve(c, approve, edits);
                              })
                            }
                            reveal={
                              admin && c.rehydration_endpoint && c.redaction_map_ref
                                ? () => resolveNames(c, chat)
                                : undefined
                            }
                            revealed={local?.card === c.id}
                            refresh={refresh}
                          />
                        ))}
                    </Fragment>
                  ),
                )}
              {(busy || (current && !chat && !message)) && <small role="status">Bitte warten…</small>}
            </div>
            <div className="composer">
              {message && <p role="alert">{message}</p>}
              {local && (
                <small className="localNote">
                  <LockKeyhole />
                  Klarnamen sind nur lokal sichtbar.
                </small>
              )}
              <div className="well">
                <textarea
                  ref={input}
                  rows={Math.min(5, draft.split('\n').length)}
                  aria-label="Nachricht"
                  placeholder="Nachricht schreiben…"
                  value={draft}
                  onChange={(e) => write(e.target.value)}
                  onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                      e.preventDefault();
                      send();
                    }
                  }}
                />
                <button
                  className="act-primary send"
                  title="Senden"
                  disabled={!draft.trim() || busy || !!pending || !selection?.model || (!!current && !chat)}
                  onClick={send}
                >
                  <ArrowUp />
                </button>
              </div>
              <div className="privacy">
                <LockKeyhole />
                {pending ? 'Bitte zuerst die Freigabe prüfen.' : 'Nachrichten gehen an ' + label + '.'}
                <span className="keys">Shift + Enter ↵</span>
              </div>
            </div>
          </dialog>,
          document.body,
        )}
    </>
  );
}
