import { useEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import {
  Activity,
  Bell,
  BookOpen,
  Bot,
  Box,
  CalendarDays,
  Camera,
  Check,
  CircleAlert,
  Cloud,
  Copy,
  Cpu,
  Database,
  FileText,
  Folder,
  Globe,
  HardDrive,
  History,
  Home,
  Image,
  Info,
  KeyRound,
  ListChecks,
  Lock,
  Mail,
  MessageSquare,
  Music,
  Network,
  Server,
  Settings,
  ShieldCheck,
  Sparkles,
  Landmark,
  Scale,
  Receipt,
  Wallet,
  Trash2,
  TriangleAlert,
  Users,
  Wifi,
  X,
  Zap,
  type LucideIcon,
} from 'lucide-react';
import { api, type ApprovalItem } from '../api';
import { payloadFields, relativeTime, type Tone } from '../client';
import { encodeQr, qrPath } from '../qr';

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
    error: error && <Notice tone="danger">{error}</Notice>,
  };
}

// The icon names a module may use in module.yaml. Anything else falls back to a box.
const icons: Record<string, LucideIcon> = {
  activity: Activity,
  bell: Bell,
  book: BookOpen,
  bot: Bot,
  box: Box,
  calendar: CalendarDays,
  camera: Camera,
  cloud: Cloud,
  cpu: Cpu,
  database: Database,
  file: FileText,
  folder: Folder,
  globe: Globe,
  'hard-drive': HardDrive,
  home: Home,
  image: Image,
  key: KeyRound,
  list: ListChecks,
  lock: Lock,
  mail: Mail,
  message: MessageSquare,
  music: Music,
  network: Network,
  server: Server,
  settings: Settings,
  shield: ShieldCheck,
  sparkles: Sparkles,
  landmark: Landmark,
  scale: Scale,
  receipt: Receipt,
  wallet: Wallet,
  users: Users,
  wifi: Wifi,
  zap: Zap,
};
export function ModuleIcon({ name }: { name?: string }) {
  const Icon = icons[name?.toLowerCase() ?? ''] ?? Box;
  return <Icon />;
}

export function Badge({
  tone: t = 'positive',
  title,
  children,
}: {
  tone?: Tone | 'accent';
  title?: string;
  children: ReactNode;
}) {
  return (
    <span className={'chip tone-' + t} title={title}>
      {children}
    </span>
  );
}

const noticeIcon = { positive: Check, info: Info, warning: TriangleAlert, danger: CircleAlert, neutral: Info };
export function Notice({ tone: t = 'info', children }: { tone?: Tone; children: ReactNode }) {
  const Icon = noticeIcon[t];
  return (
    <div className={'notice tone-' + t} role={t === 'danger' ? 'alert' : 'status'}>
      <Icon />
      <div className="grow">{children}</div>
    </div>
  );
}

export function Segmented<T extends string>({
  label,
  value,
  onChange,
  options,
}: {
  label: string;
  value: T;
  onChange: (value: T) => void;
  options: { value: T; label: string; icon?: ReactNode; disabled?: boolean; title?: string }[];
}) {
  return (
    <div className="segmented" role="radiogroup" aria-label={label}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          role="radio"
          aria-checked={option.value === value}
          disabled={option.disabled}
          title={option.title}
          onClick={() => onChange(option.value)}
        >
          {option.icon}
          {option.label}
        </button>
      ))}
    </div>
  );
}

/** A destructive icon action that asks once, in place, before it runs. */
export function ConfirmRemove({
  label,
  confirm = 'Remove',
  text,
  disabled,
  disabledReason,
  onConfirm,
}: {
  label: string;
  confirm?: string;
  /** Shows a worded button instead of the bin icon. */
  text?: string;
  disabled?: boolean;
  disabledReason?: string;
  onConfirm: () => void;
}) {
  const [armed, arm] = useState(false);
  if (armed)
    return (
      <div className="tools confirm">
        <button type="button" className="act-secondary sm" onClick={() => arm(false)} autoFocus>
          Cancel
        </button>
        <button
          type="button"
          className="act-danger-destructive sm"
          disabled={disabled}
          onClick={() => {
            arm(false);
            onConfirm();
          }}
        >
          {confirm}
        </button>
      </div>
    );
  return (
    <button
      type="button"
      className={text ? 'act-danger-mild sm' : 'iconBtn danger'}
      disabled={disabled}
      aria-label={label}
      title={disabled ? disabledReason : label}
      onClick={() => arm(true)}
    >
      {text ?? <Trash2 />}
    </button>
  );
}

/**
 * Copies text to the clipboard. The async clipboard API only exists on HTTPS
 * and localhost; a HomeCore reached over plain HTTP on the LAN falls back to
 * copying from a throwaway field.
 */
export async function copyText(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // Permission denied or the document lost focus: try the fallback.
  }
  const field = document.createElement('textarea');
  field.value = text;
  field.setAttribute('readonly', '');
  field.setAttribute('aria-hidden', 'true');
  field.className = 'offscreen';
  // An open dialog makes everything outside it inert, so the field goes inside.
  const host = document.querySelector('dialog[open]') ?? document.body;
  const focused = document.activeElement as HTMLElement | null;
  host.appendChild(field);
  field.select();
  let copied = false;
  try {
    copied = document.execCommand('copy');
  } catch {
    copied = false;
  }
  field.remove();
  focused?.focus();
  return copied;
}

export function CopyButton({
  text,
  label = 'Copy command',
  children,
}: {
  text: string;
  label?: string;
  /** With a caption the button is worded; without one it is a bare icon. */
  children?: ReactNode;
}) {
  const [state, setState] = useState<'idle' | 'copied' | 'failed'>('idle');
  useEffect(() => {
    if (state === 'idle') return;
    const timer = setTimeout(() => setState('idle'), 1600);
    return () => clearTimeout(timer);
  }, [state]);
  const status = state === 'copied' ? 'Copied' : state === 'failed' ? 'Couldn’t copy. Select the text instead.' : label;
  return (
    <button
      type="button"
      className={children ? 'act-secondary sm' : 'iconBtn'}
      aria-label={status}
      title={status}
      onClick={() => copyText(text).then((ok) => setState(ok ? 'copied' : 'failed'))}
    >
      {state === 'copied' ? <Check /> : state === 'failed' ? <CircleAlert /> : <Copy />}
      {children && (state === 'copied' ? 'Copied' : children)}
    </button>
  );
}

/**
 * A QR code drawn as inline SVG. It is always dark on white with its quiet
 * zone, whatever the skin: cameras read that reliably, inverted codes they do not.
 */
export function QrImage({ text, label }: { text: string; label: string }) {
  const qr = encodeQr(text);
  if (!qr) return null;
  const { d, box } = qrPath(qr);
  return (
    <svg className="qr" viewBox={`0 0 ${box} ${box}`} role="img" aria-label={label} shapeRendering="crispEdges">
      <rect width={box} height={box} fill="#fff" />
      <path d={d} fill="#000" />
    </svg>
  );
}

export function Sheet({
  title,
  subtitle,
  close,
  children,
  wide = false,
}: {
  title: string;
  subtitle?: ReactNode;
  close: () => void;
  children: ReactNode;
  wide?: boolean;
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
      className={'card sheet' + (wide ? ' wide' : '')}
      onCancel={(e) => {
        e.preventDefault();
        close();
      }}
    >
      <div className="sheetHead">
        <div className="grow">
          <h2>{title}</h2>
          {subtitle && <small>{subtitle}</small>}
        </div>
        <button className="iconBtn" aria-label="Close" onClick={close}>
          <X />
        </button>
      </div>
      <div className="sheetBody">{children}</div>
    </dialog>
  );
}

export function Hit({ text = '', q }: { text?: string; q: string }) {
  if (!q) return text;
  const parts = text.split(new RegExp('(' + q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + ')', 'ig'));
  return parts.map((p, i) => (i % 2 ? <mark key={i}>{p}</mark> : p));
}

function PayloadPreview({ payload }: Pick<ApprovalItem, 'payload'>) {
  const fields = payloadFields(payload);
  if (!fields.length) return null;
  return (
    <dl className="payload">
      {fields.map((field) => (
        <div key={field.label}>
          <dt>{field.label}</dt>
          <dd>
            {field.time
              ? new Date(field.value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
              : field.value}
          </dd>
        </div>
      ))}
    </dl>
  );
}

/** Core's approval queue: what a module wants to do, shown before it happens. */
export function Queue({
  items,
  refresh,
  moduleNames = {},
  title = 'Approval queue',
}: {
  items: ApprovalItem[];
  refresh: () => void;
  moduleNames?: Record<string, string>;
  title?: string;
}) {
  const { run, busy, error } = useAction();
  const [history, setHistory] = useState(false);
  const pending = items.filter((a) => a.status === 'pending');
  const shown = history ? items.filter((a) => a.status !== 'pending') : pending;
  return (
    <section className="card queue" id="queue">
      <div className="cardHead">
        <h2>{history ? 'Decision history' : title}</h2>
        <Badge tone={pending.length ? 'warning' : 'positive'}>
          {pending.length ? pending.length + ' pending' : 'All clear'}
        </Badge>
        <button className="link end" onClick={() => setHistory(!history)}>
          <History />
          {history ? 'Show pending' : 'History'}
        </button>
      </div>
      {error}
      {!shown.length && (
        <div className="quiet">
          <ShieldCheck />
          <span>{history ? 'No decisions yet.' : 'Nothing needs your approval.'}</span>
        </div>
      )}
      {shown.map((a) => (
        <article key={a.id} className="approval">
          <span className="ico tone-warning">
            <ShieldCheck />
          </span>
          <div className="grow">
            <b>{a.title}</b>
            {a.description && <p>{a.description}</p>}
            <PayloadPreview payload={a.payload} />
            <small className="meta">
              {moduleNames[a.module_id] ?? a.module_id} · <code>{a.action_type}</code>
              {relativeTime(a.created_at) && ' · ' + relativeTime(a.created_at)}
            </small>
          </div>
          {history ? (
            <Badge tone={a.status === 'approved' ? 'positive' : a.status === 'rejected' ? 'danger' : 'neutral'}>
              {a.status}
            </Badge>
          ) : (
            <div className="tools">
              <button
                disabled={busy}
                className="act-danger-mild"
                onClick={() =>
                  run(async () => {
                    await api.resolveApproval(a.id, 'rejected');
                    refresh();
                  })
                }
              >
                <X />
                Reject
              </button>
              <button
                disabled={busy}
                className="act-positive"
                onClick={() =>
                  run(async () => {
                    await api.resolveApproval(a.id, 'approved');
                    refresh();
                  })
                }
              >
                <Check />
                Approve
              </button>
            </div>
          )}
        </article>
      ))}
    </section>
  );
}
