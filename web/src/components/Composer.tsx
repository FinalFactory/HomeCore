import { useRef, useState } from 'react';
import { Bold, Code, Italic, List, Quote, Send, Trash2, X } from 'lucide-react';
import { api, type MailAccount, type MailMessage } from '../api';
import { replyRecipients } from '../client';
import { Sheet, useAction } from './shared';

type Recipients = { chips: string[]; input: string };
const empty = { chips: [], input: '' };
function addresses(value: Recipients) {
  return [...new Set([...value.chips, ...value.input.split(/[,;\s]+/)].map((s) => s.trim()).filter(Boolean))];
}
function RecipientField({
  label,
  value,
  update,
}: {
  label: string;
  value: Recipients;
  update: (next: Recipients) => void;
}) {
  function commit() {
    update({ chips: addresses(value), input: '' });
  }
  return (
    <div className="field row">
      <small>{label}</small>
      <div className="grow row wrap">
        {value.chips.map((address) => (
          <span className="recipient chip" key={address}>
            {address}
            <button
              aria-label={'Remove ' + address}
              onClick={() => update({ ...value, chips: value.chips.filter((a) => a !== address) })}
            >
              <X />
            </button>
          </span>
        ))}
        <input
          aria-label={label}
          placeholder={value.chips.length ? ' ' : label === 'To' ? 'Add recipients' : 'Optional'}
          className="grow"
          value={value.input}
          onChange={(e) => update({ ...value, input: e.target.value })}
          onBlur={commit}
          onKeyDown={(e) => {
            if (e.ctrlKey || e.metaKey) return;
            if (['Enter', ',', ';', ' '].includes(e.key)) {
              e.preventDefault();
              commit();
            }
            if (e.key === 'Backspace' && !value.input && value.chips.length)
              update({ chips: value.chips.slice(0, -1), input: value.chips.at(-1)! });
          }}
        />
      </div>
    </div>
  );
}

interface Props {
  accounts: MailAccount[];
  account: string;
  reply?: MailMessage;
  replyAll: boolean;
  close: () => void;
  sent: () => void;
}
const formats = [
  { Icon: Bold, title: 'Bold', left: '**', right: '**' },
  { Icon: Italic, title: 'Italic', left: '_', right: '_' },
  { Icon: Code, title: 'Code', left: '`', right: '`' },
  { Icon: List, title: 'List', left: '- ', right: '' },
  { Icon: Quote, title: 'Quote', left: '> ', right: '' },
];
export function Composer({ accounts, account, reply, replyAll, close, sent }: Props) {
  const [id, setId] = useState(reply?.account_id || account || accounts[0]?.id);
  const from = accounts.find((a) => a.id === id);
  const initial = reply && replyRecipients(reply, replyAll);
  const [to, setTo] = useState<Recipients>(() => ({ chips: initial?.to ?? [], input: '' }));
  const [cc, setCc] = useState<Recipients>(() => ({ chips: initial?.cc ?? [], input: '' }));
  const [bcc, setBcc] = useState<Recipients>(empty);
  const [subject, setSubject] = useState(reply ? 'Re: ' + reply.subject.replace(/^re:\s*/i, '') : '');
  const [body, setBody] = useState('');
  const editor = useRef<HTMLTextAreaElement>(null);
  const { run, error, busy } = useAction();
  const quote = reply
    ? 'On ' +
      new Date(reply.received_at).toLocaleString() +
      ', ' +
      reply.from_addr +
      ' wrote:\n' +
      (reply.body_plain || reply.snippet)
        .split('\n')
        .map((l) => '> ' + l)
        .join('\n')
    : '';
  const discard = () => {
    const dirty = body || subject || [to, cc, bcc].some((r) => r.chips.length || r.input);
    if (!busy && (!dirty || confirm('Discard this draft?'))) close();
  };
  const send = () =>
    run(async () => {
      if (!from) throw new Error('Choose a sending account.');
      const recipients = { to: addresses(to), cc: addresses(cc), bcc: addresses(bcc) };
      if (!recipients.to.length) throw new Error('Enter at least one To address.');
      if (
        Object.values(recipients)
          .flat()
          .some((a) => !/^[^\s@<>]+@[^\s@<>]+$/.test(a))
      )
        throw new Error('Check the recipient addresses.');
      if (recipients.bcc.length && from.supports_bcc === false)
        throw new Error('This mail module cannot deliver Bcc. Remove Bcc recipients before sending.');
      if (!body.trim()) throw new Error('Enter a message.');
      await api.mail.send({
        account_id: from.id,
        ...recipients,
        subject,
        body_plain: body + (quote ? '\n\n' + quote : ''),
        in_reply_to: reply?.message_id_hdr,
      });
      sent();
    });
  return (
    <Sheet title={replyAll ? 'Reply all' : reply ? 'Reply' : 'New message'} close={discard} writer>
      <div
        className="stack grow compose"
        onKeyDown={(e) => {
          if ((e.ctrlKey || e.metaKey) && e.key === 'Enter') {
            e.preventDefault();
            if (!e.repeat) send();
          }
        }}
      >
        <div className="scroll grow draft">
          <div className="field">
            <div className="row">
              <small>From</small>
              <select aria-label="From" value={id ?? ''} onChange={(e) => setId(e.target.value)}>
                {!from && <option value={id ?? ''}>Choose identity</option>}
                {accounts.map((a) => (
                  <option key={a.id} value={a.id}>
                    {a.label !== a.email_address ? a.label + ' · ' : ''}
                    {a.email_address}
                  </option>
                ))}
              </select>
            </div>
            {from && (
              <div className="row verified">
                <span className="chip route">
                  SMTP · {from.smtp_host}:{from.smtp_port}
                </span>
              </div>
            )}
          </div>
          <RecipientField label="To" value={to} update={setTo} />
          <RecipientField label="Cc" value={cc} update={setCc} />
          {from?.supports_bcc !== false ? (
            <RecipientField label="Bcc" value={bcc} update={setBcc} />
          ) : (
            addresses(bcc).length > 0 && (
              <button onClick={() => setBcc(empty)}>Remove unsupported Bcc recipients</button>
            )
          )}
          <input
            className="subject"
            aria-label="Subject"
            placeholder="Subject"
            value={subject}
            onChange={(e) => setSubject(e.target.value)}
          />
          <textarea
            className="editor"
            ref={editor}
            aria-label="Message"
            value={body}
            placeholder="Write your message…"
            onChange={(e) => setBody(e.target.value)}
          />
          {quote && (
            <details>
              <summary>Quoted reply</summary>
              <blockquote>{quote}</blockquote>
            </details>
          )}
        </div>
        <div className="format row">
          {formats.map(({ Icon, title, left, right }) => (
            <button
              key={title}
              aria-label={title}
              title={title}
              onClick={() => {
                const el = editor.current!;
                const { selectionStart: start, selectionEnd: end } = el;
                const selection = body.slice(start, end);
                setBody(
                  body.slice(0, start) +
                    left +
                    selection.replaceAll('\n', right ? '\n' : '\n' + left) +
                    right +
                    body.slice(end),
                );
                el.focus();
                requestAnimationFrame(() => el.setSelectionRange(start + left.length, end + left.length));
              }}
            >
              <Icon />
            </button>
          ))}
          <small className="end">Plain text</small>
        </div>
        {error}
        <div className="sendBar row">
          <button className="act-primary" onClick={send} disabled={busy}>
            <Send />
            {busy ? 'Sending…' : 'Send'}
          </button>
          <kbd>Ctrl Enter</kbd>
          <button className="act-danger-mild end" disabled={busy} onClick={discard}>
            <Trash2 />
            Discard
          </button>
        </div>
      </div>
    </Sheet>
  );
}
