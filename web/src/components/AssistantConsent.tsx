import { useEffect, useRef, useState, type CSSProperties } from 'react';
import { Check, ChevronRight, Clock3, Fingerprint, LockKeyhole, ShieldCheck } from 'lucide-react';
import { type Args, type Consent } from '../assistant';
import { req } from '../api';
import { ModuleIcon, useResource } from './shared';

function Hold({ disabled, approve, label }: { disabled: boolean; approve: () => void; label: string }) {
  const [progress, set] = useState(0);
  const frame = useRef(0);
  function stop() {
    cancelAnimationFrame(frame.current);
    frame.current = 0;
    set(0);
  }
  useEffect(() => {
    window.addEventListener('blur', stop);
    document.addEventListener('visibilitychange', stop);
    if (disabled) stop();
    return () => {
      cancelAnimationFrame(frame.current);
      window.removeEventListener('blur', stop);
      document.removeEventListener('visibilitychange', stop);
    };
  }, [disabled]);
  function start() {
    if (frame.current || disabled) return;
    const began = performance.now();
    function tick(now: number) {
      const elapsed = now - began;
      if (elapsed >= 800) {
        stop();
        approve();
        return;
      }
      set(Math.max(0, elapsed / 800));
      frame.current = requestAnimationFrame(tick);
    }
    frame.current = requestAnimationFrame(tick);
  }
  const content = (
    <>
      <svg className="ring" viewBox="0 0 24 24" fill="none" stroke="currentColor" aria-hidden>
        <circle className="track" cx="12" cy="12" r="9" />
        <circle className="arc" cx="12" cy="12" r="9" pathLength="1" />
        <circle className="core" cx="12" cy="12" r="3" />
      </svg>
      {label}
    </>
  );
  return (
    <button
      type="button"
      className="hold"
      disabled={disabled}
      style={{ '--p': progress } as CSSProperties}
      data-holding={progress > 0 || undefined}
      onPointerDown={(e) => {
        if (!e.isPrimary || e.button !== 0) return;
        e.currentTarget.setPointerCapture(e.pointerId);
        start();
      }}
      onPointerMove={(e) => {
        if (!frame.current) return;
        const b = e.currentTarget.getBoundingClientRect();
        if (e.clientX < b.left || e.clientX > b.right || e.clientY < b.top || e.clientY > b.bottom) stop();
      }}
      onPointerUp={stop}
      onPointerCancel={stop}
      onLostPointerCapture={stop}
      onBlur={stop}
      onContextMenu={(e) => e.preventDefault()}
      onKeyDown={(e) => {
        if (e.key === ' ' || e.key === 'Enter') {
          e.preventDefault();
          if (!e.repeat) start();
        }
      }}
      onKeyUp={(e) => {
        if (e.key === ' ' || e.key === 'Enter') stop();
      }}
    >
      <span className="holdFill" />
      <span className="holdLabel">{content}</span>
      <span className="holdLabel over" aria-hidden>
        {content}
      </span>
    </button>
  );
}

const fields: Record<string, string> = {
  account_id: 'Von',
  to: 'An',
  subject: 'Betreff',
  body: 'Text',
  title: 'Titel',
  start: 'Beginn',
  end: 'Ende',
  all_day: 'Ganztags',
  location: 'Ort',
  description: 'Notizen',
};
const states = {
  approved: 'Freigegeben',
  denied: 'Abgelehnt',
  expired: 'Abgelaufen',
  pending: 'Freigabe erforderlich',
};

type Props = {
  card: Consent;
  provider: string;
  busy: boolean;
  resolve: (approve: boolean, edits?: Args) => void;
  reveal?: () => void;
  revealed: boolean;
  refresh: () => void;
};

export function AssistantConsent({ card, provider, busy, resolve, reveal, revealed, refresh }: Props) {
  const [now, setNow] = useState(Date.now);
  const [changes, set] = useState<Args>({});
  const seconds = Math.max(0, Math.ceil((Date.parse(card.expires_at) - now) / 1000));
  const status = card.status === 'pending' && !seconds ? 'expired' : card.status;
  const pending = status === 'pending';
  useEffect(() => {
    if (!pending) {
      if (card.status === 'pending') refresh();
      return;
    }
    const timer = window.setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(timer);
  }, [pending, card.status, refresh]);
  const sending = pending && card.tool_name === 'mail.send_message';
  const accounts = useResource(sending ? card.id : '', async () =>
    sending
      ? (await req<{ accounts: { id: string; email_address: string }[] }>('/m/core.mail/accounts')).accounts
      : undefined,
  );
  const edited = pending && Object.keys(changes).length > 0;
  const edits = edited ? { ...changes } : undefined;
  if (edits && typeof edits.to === 'string') edits.to = edits.to.split(',').map((s) => s.trim());
  const draft = { ...card.arguments, ...edits };
  const draftJSON = JSON.stringify(draft);
  const invalid =
    (sending && !accounts.data?.some((a) => a.id === draft.account_id)) ||
    card.editable_fields.some(
      (key) => !['description', 'location', 'all_day'].includes(key) && !String(draft[key] ?? '').trim(),
    );
  const preview = edited ? draft : card.preview_payload;
  const [digest, setDigest] = useState('');
  useEffect(() => {
    let active = true;
    setDigest('');
    if (edited && crypto.subtle) {
      // Built-in drafts have flat ASCII field names. Match Go's sorted keys and HTML escaping.
      const sorted = JSON.parse(draftJSON);
      const data = JSON.stringify(sorted, Object.keys(sorted).sort()).replace(
        /[<>&\u2028\u2029]/g,
        (c) => '\\u' + c.charCodeAt(0).toString(16).padStart(4, '0'),
      );
      const bytes = new TextEncoder().encode('{"arguments":' + data + ',"preview_payload":' + data + '}');
      crypto.subtle.digest('SHA-256', bytes).then((hash) => {
        if (active) setDigest(Array.from(new Uint8Array(hash), (b) => b.toString(16).padStart(2, '0')).join(''));
      });
    }
    return () => {
      active = false;
    };
  }, [draftJSON, edited]);
  const hash = edited ? digest : card.payload_sha256;
  return (
    <article className="consent" data-state={status} style={{ '--left': seconds / 600 } as CSSProperties}>
      <div className="ttl">
        <i />
      </div>
      <div className="cHead">
        {status === 'approved' ? <Check /> : <LockKeyhole />}
        <span className="label">{states[status]}</span>
        {pending && (
          <span className={'row end timer' + (seconds <= 60 ? ' urgent' : '')}>
            <Clock3 />
            {Math.floor(seconds / 60)}:{String(seconds % 60).padStart(2, '0')}
          </span>
        )}
      </div>
      <div className="cBody">
        <h3 className="cTitle">
          {!card.summary_text.toLowerCase().includes(provider.toLowerCase()) && (
            <span className="prov">{provider} · </span>
          )}
          {card.summary_text}
        </h3>
        <div className="badges">
          <span className="chip">
            <ModuleIcon
              name={card.module_id.split('.')[1] === 'accounting' ? 'landmark' : card.module_id.split('.')[1]}
            />
            {card.module_id}
          </span>
          <span className={'chip ' + (card.privacy_mode === 'plaintext' ? 'tone-warning' : 'tone-positive')}>
            <ShieldCheck />
            {card.privacy_badge}
          </span>
        </div>
        {pending && card.editable_fields.length > 0 && (
          <div className="draft">
            {card.editable_fields.map((key) => {
              const value = changes[key] ?? card.arguments[key] ?? '';
              const update = (v: string | boolean) => set({ ...changes, [key]: v });
              return (
                <label className="fRow" key={key}>
                  <span>{fields[key] ?? key}</span>
                  {key === 'account_id' && accounts.data ? (
                    <select disabled={busy} value={String(value)} onChange={(e) => update(e.target.value)}>
                      {!accounts.data.some((a) => a.id === value) && (
                        <option value={String(value)}>Unbekannt · {String(value)}</option>
                      )}
                      {accounts.data.map((a) => (
                        <option key={a.id} value={a.id}>
                          {a.email_address}
                        </option>
                      ))}
                    </select>
                  ) : key === 'all_day' ? (
                    <input
                      type="checkbox"
                      disabled={busy}
                      checked={value === true}
                      onChange={(e) => update(e.target.checked)}
                    />
                  ) : ['body', 'description'].includes(key) ? (
                    <textarea disabled={busy} value={String(value)} onChange={(e) => update(e.target.value)} />
                  ) : (
                    <input
                      disabled={busy}
                      value={Array.isArray(value) ? value.join(', ') : String(value)}
                      onChange={(e) => update(e.target.value)}
                    />
                  )}
                </label>
              );
            })}
          </div>
        )}
        {accounts.error && <small role="alert">{accounts.error}</small>}
        <details className="inspect">
          <summary>
            <ChevronRight className="chev" />
            Exakte Daten prüfen (JSON)
          </summary>
          <pre>{JSON.stringify({ arguments: draft, preview_payload: preview }, null, 2)}</pre>
        </details>
        <div className="digest">
          <Fingerprint />
          SHA-256 <code title={hash}>{hash ? hash.slice(0, 12) + '…' : 'Neu berechnet beim Freigeben'}</code>
          {edited && (
            <button className="end" disabled={busy} onClick={() => set({})}>
              Zurücksetzen
            </button>
          )}
        </div>
        {pending && (
          <>
            <div className="cActions">
              <button type="button" className="act-secondary" disabled={busy} onClick={() => resolve(false)}>
                Abbrechen
              </button>
              <Hold
                key={draftJSON}
                disabled={busy || invalid}
                label={
                  edited
                    ? 'Änderung freigeben'
                    : card.tool_name === 'mail.send_message'
                      ? 'Halten zum Senden'
                      : 'Halten zum Freigeben'
                }
                approve={() => {
                  if (Date.now() < Date.parse(card.expires_at)) resolve(true, edits);
                }}
              />
            </div>
            <small className="cHint">
              {edited && 'Entwurf geändert. Bitte erneut prüfen. '}800 ms gedrückt halten · Maus, Touch, Leertaste oder
              Enter
            </small>
          </>
        )}
        {status === 'approved' && reveal && (
          <button className="act-secondary" aria-pressed={revealed} disabled={busy} onClick={reveal}>
            <LockKeyhole />
            {revealed ? 'Referenzen wieder verbergen' : 'Referenzen lokal auflösen'}
          </button>
        )}
      </div>
    </article>
  );
}
