import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { Check, X, ShieldCheck } from 'lucide-react';
import { api, type ApprovalItem } from '../api';

export const tone = (color: string) => ({ '--c': color }) as CSSProperties;
export const errorText = (err: unknown) => (err instanceof Error ? err.message : 'Request failed');

// Keep the last response during background refresh, discard it on a query change.
export function useResource<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
  revision = 0,
  delay = 0,
) {
  const [result, set] = useState<{ key: string; data?: T; error?: string }>();
  const loader = useRef(load);
  loader.current = load;
  useEffect(() => {
    const controller = new AbortController();
    const timer = setTimeout(
      () =>
        loader
          .current(controller.signal)
          .then((data) => {
            if (!controller.signal.aborted) set({ key, data });
          })
          .catch((err) => {
            if (!controller.signal.aborted) set({ key, error: errorText(err) });
          }),
      delay,
    );
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [key, revision, delay]);
  return result?.key === key ? result : { data: undefined, error: undefined };
}

export function useAction() {
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const run = async (work: () => Promise<void>) => {
    if (busy) return;
    setBusy(true);
    setError('');
    try {
      await work();
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  };
  return {
    run,
    busy,
    error: error && (
      <div className="error" role="alert">
        {error}
      </div>
    ),
  };
}

export function Sheet({
  title,
  close,
  children,
  writer = false,
}: {
  title: string;
  close: () => void;
  children: ReactNode;
  writer?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const dialog = ref.current!;
    dialog.showModal();
    dialog.querySelector<HTMLElement>('input, textarea, select')?.focus();
    return () => dialog.close();
  }, []);
  return (
    <dialog
      ref={ref}
      aria-label={title}
      className={'card sheet ' + (writer ? 'writer' : '')}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
    >
      <div className={'row between ' + (writer ? 'writeHead' : 'heading')}>
        <h2>{title}</h2>
        <button className="act-ghost" aria-label="Close" onClick={close}>
          <X />
        </button>
      </div>
      {children}
    </dialog>
  );
}

export function Hit({ text = '', q }: { text?: string; q: string }) {
  if (!q) return text;
  const parts = text.split(new RegExp('(' + q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')', 'ig'));
  return parts.map((p, i) => (i % 2 ? <mark key={i}>{p}</mark> : p));
}

export function Appointment({ payload }: Pick<ApprovalItem, 'payload'>) {
  function field(key: string) {
    const value = payload?.[key];
    return typeof value === 'string' && value.trim() ? value : 'Not specified';
  }
  function time(key: string) {
    const iso = field(key);
    return Number.isFinite(Date.parse(iso)) ? new Date(iso).toLocaleString() : iso;
  }
  return (
    <dl className="appointment">
      <dt>Title</dt>
      <dd>{field('title')}</dd>
      <dt>Starts</dt>
      <dd>{time('start_iso')}</dd>
      <dt>Ends</dt>
      <dd>{time('end_iso')}</dd>
      <dt>Location</dt>
      <dd>{field('location')}</dd>
    </dl>
  );
}

export function Queue({
  items,
  refresh,
  title = 'Approval queue',
}: {
  items: ApprovalItem[];
  refresh: () => void;
  title?: string;
}) {
  const { run, busy, error } = useAction();
  const [history, setHistory] = useState(false);
  const pending = items.filter((a) => a.status === 'pending');
  const shown = history ? items.filter((a) => a.status !== 'pending') : pending;
  return (
    <section className="card pad queue" id="queue">
      <div className="row heading wrap">
        <h2>{history ? 'History' : title}</h2>
        <span className="chip amber">{pending.length} pending</span>
        <button className="link end" onClick={() => setHistory(!history)}>
          {history ? 'Pending' : 'History'}
        </button>
      </div>
      {error}
      {!shown.length && (
        <p className="row">
          <ShieldCheck /> {history ? 'No decisions yet.' : 'Nothing needs your approval.'}
        </p>
      )}
      {shown.map((a) => (
        <div key={a.id} className="line action row wrap">
          <div className="grow">
            <b>{a.title}</b>
            <small>{a.description}</small>
            {a.action_type === 'calendar.create_event' && <Appointment payload={a.payload} />}
            <small>
              {a.module_id} · {a.action_type}
            </small>
          </div>
          {history ? (
            <span className="chip">{a.status}</span>
          ) : (
            <div className="tools">
              {(['approved', 'rejected'] as const).map((d) => (
                <button
                  key={d}
                  disabled={busy}
                  className={d === 'approved' ? 'act-positive' : 'act-danger-mild'}
                  onClick={() =>
                    run(async () => {
                      await api.resolveApproval(a.id, d);
                      refresh();
                    })
                  }
                >
                  {d === 'approved' ? (
                    <>
                      <Check />
                      Approve
                    </>
                  ) : (
                    <>
                      <X />
                      Reject
                    </>
                  )}
                </button>
              ))}
            </div>
          )}
        </div>
      ))}
    </section>
  );
}
