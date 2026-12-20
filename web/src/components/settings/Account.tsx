import { useState } from 'react';
import { Fingerprint, KeyRound, LogOut, Plus } from 'lucide-react';
import { api, type PasskeyInfo, type User } from '../../api';
import { canDeletePasskey, canRemovePassword, relativeTime } from '../../client';
import { createPasskey, passkeysSupported } from '../../webauthn';
import { Badge, ConfirmRemove, Notice, useAction, useResource } from '../shared';

const day = (iso: string) =>
  new Date(iso).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' });

export function AccountSection({ user, logout }: { user: User; logout: () => void }) {
  const [rev, bump] = useState(0);
  const security = useResource('passkeys', api.listPasskeys, rev);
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
    </>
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
