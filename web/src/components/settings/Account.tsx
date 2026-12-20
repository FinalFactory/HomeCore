import { useEffect, useState } from 'react';
import { Fingerprint, KeyRound, LogOut, Monitor, MonitorSmartphone, Plus, QrCode, Smartphone } from 'lucide-react';
import { api, type PairingCode, type PasskeyInfo, type SessionInfo, type User } from '../../api';
import { canDeletePasskey, canRemovePassword, clock, deviceKind, relativeTime, secondsLeft } from '../../client';
import { createPasskey, passkeysSupported } from '../../webauthn';
import { Badge, ConfirmRemove, CopyButton, Notice, QrImage, useAction, useResource } from '../shared';

const day = (iso: string) =>
  new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

export function AccountSection({ user, logout }: { user: User; logout: () => void }) {
  const [rev, bump] = useState(0);
  const security = useResource('passkeys', api.listPasskeys, rev);
  const [sessionRev, setSessionRev] = useState(0);
  const sessions = useResource('sessions', api.listSessions, sessionRev);
  const reloadSessions = () => setSessionRev((n) => n + 1);
  const [notice, setNotice] = useState('');
  const done = (message: string) => {
    setNotice(message);
    bump((n) => n + 1);
  };
  const passkeys = security.data?.passkeys ?? [];
  const hasPassword = security.data?.has_password ?? false;

  return (
    <>
      <section className="card identity">
        <span className="avatar xl">{user.display_name.slice(0, 1).toUpperCase()}</span>
        <div className="grow">
          <h2>{user.display_name}</h2>
          <div className="tags">
            <code className="handle">@{user.username}</code>
            <Badge tone={user.role === 'admin' ? 'accent' : 'neutral'}>
              {user.role === 'admin' ? 'Administrator' : 'Member'}
            </Badge>
            {security.data && (
              <Badge tone="neutral">
                {passkeys.length} {passkeys.length === 1 ? 'passkey' : 'passkeys'}
                {hasPassword ? ' + password' : ' · no password'}
              </Badge>
            )}
          </div>
        </div>
        <button className="act-secondary" onClick={logout}>
          <LogOut />
          Sign out
        </button>
      </section>

      {notice && <Notice tone="positive">{notice}</Notice>}
      {security.error && (
        <Notice tone="danger">
          Couldn’t load your sign-in methods ({security.error}).{' '}
          <button className="link" onClick={() => bump((n) => n + 1)}>
            Retry
          </button>
        </Notice>
      )}
      {!security.data && !security.error && <p className="quiet">Loading your sign-in methods…</p>}

      {security.data && (
        <>
          <Passkeys passkeys={passkeys} hasPassword={hasPassword} done={done} />
          <Password key={rev} hasPassword={hasPassword} passkeyCount={passkeys.length} done={done} />
        </>
      )}

      <PairDevice sessions={sessions.data?.sessions} reload={reloadSessions} />
      <Sessions sessions={sessions.data?.sessions} loadError={sessions.error} reload={reloadSessions} logout={logout} />
    </>
  );
}

/** A live pairing code, with the sessions that existed when it was made. */
type Pairing = PairingCode & { known?: string[]; ttl: number };

function PairDevice({ sessions, reload }: { sessions?: SessionInfo[]; reload: () => void }) {
  const { busy, run, error } = useAction();
  const [pairing, setPairing] = useState<Pairing>();
  const [paired, setPaired] = useState('');
  const [now, setNow] = useState(() => Date.now());
  const left = secondsLeft(pairing?.expires_at, now);
  const expired = !!pairing && left === 0;
  const live = pairing && !expired ? pairing : undefined;

  // Tick the countdown, and look for the new device every few seconds.
  useEffect(() => {
    if (!live) return;
    let ticks = 0;
    const timer = setInterval(() => {
      setNow(Date.now());
      if (++ticks % 4 === 0) reload();
    }, 1000);
    return () => clearInterval(timer);
  }, [live?.code]);

  // A session that was not there when the code was made is the device that used it.
  const arrived = live?.known && sessions?.find((s) => !live.known!.includes(s.id));
  useEffect(() => {
    if (!arrived) return;
    setPaired(arrived.device_name);
    setPairing(undefined);
  }, [arrived]);

  const generate = () =>
    run(async () => {
      const code = await api.pairCreate();
      const issued = Date.now();
      setPaired('');
      setNow(issued);
      setPairing({ ...code, known: sessions?.map((s) => s.id), ttl: Math.max(1, secondsLeft(code.expires_at, issued)) });
    });

  return (
    <section className="card">
      <div className="cardHead">
        <span className="ico">
          <Smartphone />
        </span>
        <div className="grow">
          <h2>Pair Android / mobile device</h2>
          <small>
            Sign the HomeCore app in without typing a password. A pairing code works once and expires after five
            minutes.
          </small>
        </div>
        {!live && (
          <button className="act-primary" disabled={busy} onClick={generate}>
            <QrCode />
            {busy ? 'Generating…' : expired ? 'Generate a new code' : 'Generate pairing code'}
          </button>
        )}
      </div>
      {error}
      {paired && <Notice tone="positive">“{paired}” is now signed in. It is listed under Active sessions.</Notice>}
      {expired && (
        <Notice tone="warning">That pairing code has expired. Generate a new one when your device is ready.</Notice>
      )}
      {live && (
        <>
          <div className="pairing">
            <div className="qrFrame">
              <QrImage text={live.pair_uri} label="QR code with the pairing link" />
            </div>
            <div className="pairingBody">
              <div>
                <span className="label">Pairing code</span>
                <div className="pairCode">
                  <output aria-label={'Pairing code ' + live.code.split('').join(' ')}>{live.code}</output>
                  <CopyButton text={live.code} label="Copy pairing code" />
                </div>
              </div>
              <div className="countdown" role="timer" aria-label={'Code expires in ' + clock(left)}>
                <div className="row between">
                  <small>Expires in</small>
                  <b className={left <= 30 ? 'low' : ''}>{clock(left)}</b>
                </div>
                <progress max={live.ttl} value={left} />
              </div>
              <div>
                <span className="label">Pairing link</span>
                <div className="command">
                  <code>{live.pair_uri}</code>
                  <CopyButton text={live.pair_uri} label="Copy pairing link" />
                </div>
              </div>
              <div className="tools">
                <button className="act-secondary sm" disabled={busy} onClick={generate}>
                  New code
                </button>
                <button className="act-ghost sm" onClick={() => setPairing(undefined)}>
                  Hide
                </button>
              </div>
            </div>
          </div>
          <ol className="pairSteps">
            <li>Open the HomeCore app on your device and choose to pair it.</li>
            <li>Scan the QR code, or enter this server’s address and the pairing code.</li>
            <li>This page confirms as soon as the device is signed in.</li>
          </ol>
          <small className="footnote">
            Anyone who gets this code while it is valid can sign in as you. Don’t share a screenshot of it.
          </small>
        </>
      )}
    </section>
  );
}

function Sessions({
  sessions,
  loadError,
  reload,
  logout,
}: {
  sessions?: SessionInfo[];
  loadError?: string;
  reload: () => void;
  logout: () => void;
}) {
  const { busy, run, error } = useAction();
  const [notice, setNotice] = useState('');
  const others = sessions?.filter((s) => !s.current) ?? [];
  const revoke = (targets: SessionInfo[], message: string) =>
    run(async () => {
      setNotice('');
      try {
        for (const target of targets) await api.revokeSession(target.id);
        setNotice(message);
      } finally {
        reload();
      }
    });

  return (
    <section className="card">
      <div className="cardHead">
        <span className="ico">
          <MonitorSmartphone />
        </span>
        <div className="grow">
          <h2>Active sessions</h2>
          <small>Every browser and device signed in to your account. Revoke any you don’t recognise.</small>
        </div>
        {sessions && (
          <Badge tone="neutral">
            {sessions.length} {sessions.length === 1 ? 'device' : 'devices'}
          </Badge>
        )}
      </div>
      {error}
      {notice && <Notice tone="positive">{notice}</Notice>}
      {loadError && (
        <Notice tone="danger">
          Couldn’t load your sessions ({loadError}).{' '}
          <button className="link" onClick={reload}>
            Retry
          </button>
        </Notice>
      )}
      {!sessions && !loadError && <p className="quiet">Loading your sessions…</p>}
      {sessions && (
        <ul className="rows">
          {sessions.map((s) => (
            <li key={s.id}>
              <span className={'ico' + (s.current ? '' : ' tone-neutral')}>
                {deviceKind(s.device_name) === 'phone' ? <Smartphone /> : <Monitor />}
              </span>
              <div className="grow">
                <b className="row wrap">
                  <span className="clip">{s.device_name}</span>
                  {s.current && <Badge tone="positive">This device</Badge>}
                </b>
                <small>
                  Signed in {relativeTime(s.created_at)} · stays signed in until {day(s.expires_at)}
                </small>
              </div>
              {s.current ? (
                <button className="act-ghost sm" onClick={logout}>
                  <LogOut />
                  Sign out
                </button>
              ) : (
                <ConfirmRemove
                  text="Revoke"
                  confirm="Revoke"
                  label={'Revoke the session on ' + s.device_name}
                  disabled={busy}
                  onConfirm={() => revoke([s], '“' + s.device_name + '” was signed out.')}
                />
              )}
            </li>
          ))}
        </ul>
      )}
      {others.length > 1 && (
        <div className="subRow">
          <div className="grow">
            <b>Sign out everywhere else</b>
            <small>Revokes all {others.length} other sessions and keeps this one.</small>
          </div>
          <ConfirmRemove
            text="Revoke all others"
            confirm={'Revoke ' + others.length + ' sessions'}
            label="Revoke all other sessions"
            disabled={busy}
            onConfirm={() => revoke(others, others.length + ' other sessions were signed out.')}
          />
        </div>
      )}
    </section>
  );
}

function Passkeys({
  passkeys,
  hasPassword,
  done,
}: {
  passkeys: PasskeyInfo[];
  hasPassword: boolean;
  done: (message: string) => void;
}) {
  const { busy, run, error } = useAction();
  const [label, setLabel] = useState('');
  const removable = canDeletePasskey(passkeys.length, hasPassword);
  return (
    <section className="card">
      <div className="cardHead">
        <span className="ico">
          <Fingerprint />
        </span>
        <div className="grow">
          <h2>Passkeys</h2>
          <small>Sign in with your fingerprint, face, device PIN or a security key. Nothing to remember.</small>
        </div>
        <Badge tone={passkeys.length ? 'positive' : 'neutral'}>{passkeys.length} enrolled</Badge>
      </div>
      {error}
      {passkeys.length ? (
        <ul className="rows">
          {passkeys.map((pk) => (
            <li key={pk.id}>
              <span className="ico tone-neutral">
                <KeyRound />
              </span>
              <div className="grow">
                <b className="clip">{pk.name}</b>
                <small>
                  Added {day(pk.created_at)} ·{' '}
                  {pk.last_used_at ? 'Last used ' + relativeTime(pk.last_used_at) : 'Not used yet'}
                </small>
              </div>
              <ConfirmRemove
                label={'Remove passkey ' + pk.name}
                disabled={busy || !removable}
                disabledReason="This is your only way to sign in. Add another passkey or a backup password first."
                onConfirm={() =>
                  run(async () => {
                    await api.deletePasskey(pk.id);
                    done('Passkey “' + pk.name + '” removed.');
                  })
                }
              />
            </li>
          ))}
        </ul>
      ) : (
        <p className="quiet">No passkeys yet. Add one to sign in without your password.</p>
      )}
      {!removable && passkeys.length > 0 && (
        <small className="footnote">
          This passkey is your only way to sign in, so it can’t be removed until you add another passkey or a backup
          password.
        </small>
      )}
      {passkeysSupported() ? (
        <form
          className="addRow"
          onSubmit={(e) => {
            e.preventDefault();
            run(async () => {
              const start = await api.addPasskeyBegin();
              const credential = await createPasskey(start.options);
              const name = label.trim() || 'Passkey';
              await api.addPasskeyFinish({ challenge_id: start.challenge_id, name, credential });
              setLabel('');
              done('Passkey “' + name + '” added.');
            });
          }}
        >
          <label className="field grow">
            <span>Add a passkey</span>
            <input
              placeholder="Name it, e.g. Phone, Laptop, YubiKey"
              maxLength={80}
              value={label}
              onChange={(e) => setLabel(e.target.value)}
            />
          </label>
          <button className="act-primary" disabled={busy}>
            <Plus />
            {busy ? 'Waiting for passkey…' : 'Add passkey'}
          </button>
        </form>
      ) : (
        <Notice tone="warning">Passkeys need a secure connection. Open HomeCore over HTTPS to add one.</Notice>
      )}
    </section>
  );
}

function Password({
  hasPassword,
  passkeyCount,
  done,
}: {
  hasPassword: boolean;
  passkeyCount: number;
  done: (message: string) => void;
}) {
  const { busy, run, error } = useAction();
  const [current, setCurrent] = useState('');
  const [next, setNext] = useState('');
  const [again, setAgain] = useState('');
  const [removing, setRemoving] = useState(false);
  const mismatch = again.length > 0 && next !== again;
  const ready = next.length >= 8 && next === again && (!hasPassword || current.length > 0);

  return (
    <section className="card">
      <div className="cardHead">
        <span className="ico">
          <KeyRound />
        </span>
        <div className="grow">
          <h2>{hasPassword ? 'Password' : 'Backup password'}</h2>
          <small>
            {hasPassword
              ? 'Used with your username on devices that don’t support passkeys.'
              : 'Optional. You sign in with passkeys only; a password is a fallback for devices that can’t use them.'}
          </small>
        </div>
        <Badge tone={hasPassword ? 'positive' : 'neutral'}>{hasPassword ? 'Set' : 'Not set'}</Badge>
      </div>
      {error}
      <form
        className="formGrid"
        onSubmit={(e) => {
          e.preventDefault();
          run(async () => {
            await api.setPassword({ current_password: current, new_password: next });
            done(hasPassword ? 'Password changed.' : 'Backup password set.');
          });
        }}
      >
        {hasPassword && (
          <label className="field span">
            <span>Current password</span>
            <input
              type="password"
              autoComplete="current-password"
              value={current}
              onChange={(e) => setCurrent(e.target.value)}
            />
          </label>
        )}
        <label className="field">
          <span>New password</span>
          <input
            type="password"
            autoComplete="new-password"
            minLength={8}
            value={next}
            onChange={(e) => setNext(e.target.value)}
          />
          <small>At least 8 characters.</small>
        </label>
        <label className="field">
          <span>Confirm new password</span>
          <input
            type="password"
            autoComplete="new-password"
            aria-invalid={mismatch}
            value={again}
            onChange={(e) => setAgain(e.target.value)}
          />
          <small className={mismatch ? 'bad' : ''}>{mismatch ? 'Passwords don’t match.' : 'Type it once more.'}</small>
        </label>
        <div className="formActions span">
          <button className="act-primary" disabled={busy || !ready}>
            {hasPassword ? 'Change password' : 'Set backup password'}
          </button>
        </div>
      </form>

      {canRemovePassword(passkeyCount, hasPassword) && (
        <div className="subRow">
          <div className="grow">
            <b>Go passkey-only</b>
            <small>Remove your password and sign in with passkeys alone.</small>
          </div>
          {removing ? (
            <form
              className="tools confirm"
              onSubmit={(e) => {
                e.preventDefault();
                run(async () => {
                  await api.setPassword({ current_password: current, new_password: '' });
                  done('Password removed. You now sign in with passkeys only.');
                });
              }}
            >
              <input
                type="password"
                aria-label="Current password"
                placeholder="Current password"
                autoComplete="current-password"
                autoFocus
                value={current}
                onChange={(e) => setCurrent(e.target.value)}
              />
              <button type="button" className="act-secondary" onClick={() => setRemoving(false)}>
                Cancel
              </button>
              <button className="act-danger-destructive" disabled={busy || !current}>
                Remove password
              </button>
            </form>
          ) : (
            <button className="act-danger-mild" onClick={() => setRemoving(true)}>
              Remove password…
            </button>
          )}
        </div>
      )}
    </section>
  );
}
