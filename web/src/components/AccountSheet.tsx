import { useState } from 'react';
import { Fingerprint, KeyRound, Plus, Trash2, Users } from 'lucide-react';
import { api, type User } from '../api';
import { createPasskey, passkeysSupported } from '../webauthn';
import { Sheet, useAction, useResource } from './shared';

export function AccountSheet({ user, close }: { user: User; close: () => void }) {
  const [rev, bump] = useState(0);
  const reload = () => bump((n) => n + 1);
  const security = useResource('passkeys', api.listPasskeys, rev);
  const users = useResource('users', user.role === 'admin' ? api.listUsers : () => Promise.resolve({ users: [] }), rev);
  const { busy, run, error } = useAction();

  const [keyLabel, setKeyLabel] = useState('');
  const [currentPw, setCurrentPw] = useState('');
  const [newPw, setNewPw] = useState('');
  const [notice, setNotice] = useState('');

  const [memberUsername, setMemberUsername] = useState('');
  const [memberDisplay, setMemberDisplay] = useState('');
  const [memberPassword, setMemberPassword] = useState('');
  const [memberRole, setMemberRole] = useState<'member' | 'admin'>('member');

  const canPasskey = passkeysSupported();
  const hasPassword = security.data?.has_password ?? false;
  const passkeys = security.data?.passkeys ?? [];

  return (
    <Sheet title={`Account · ${user.display_name}`} close={close}>
      <small>
        Signed in as <code>{user.username}</code> ({user.role})
      </small>
      {notice && <p className="chip">{notice}</p>}
      {error}

      <section className="stack">
        <div className="row between wrap">
          <h3 className="row">
            <Fingerprint />
            Passkeys
          </h3>
          <span className="chip">{passkeys.length} enrolled</span>
        </div>
        {passkeys.map((pk) => (
          <div key={pk.id} className="row between card pad">
            <div className="grow">
              <b>{pk.name}</b>
              <small className="clip">
                Added {new Date(pk.created_at).toLocaleDateString()}
                {pk.last_used_at ? ` · Last used ${new Date(pk.last_used_at).toLocaleDateString()}` : ''}
              </small>
            </div>
            <button
              className="act-danger"
              disabled={busy || (!hasPassword && passkeys.length <= 1)}
              title={!hasPassword && passkeys.length <= 1 ? 'Add another passkey or password before deleting your last passkey' : 'Remove passkey'}
              onClick={() =>
                run(async () => {
                  setNotice('');
                  await api.deletePasskey(pk.id);
                  setNotice('Passkey removed.');
                  reload();
                })
              }
            >
              <Trash2 />
            </button>
          </div>
        ))}
        {canPasskey ? (
          <div className="row wrap">
            <input
              className="grow"
              placeholder="Passkey label (e.g. Desktop, Phone, YubiKey)"
              value={keyLabel}
              onChange={(e) => setKeyLabel(e.target.value)}
            />
            <button
              className="act-primary"
              disabled={busy}
              onClick={() =>
                run(async () => {
                  setNotice('');
                  const start = await api.addPasskeyBegin();
                  const credential = await createPasskey(start.options);
                  await api.addPasskeyFinish({
                    challenge_id: start.challenge_id,
                    name: keyLabel.trim() || 'Passkey',
                    credential,
                  });
                  setKeyLabel('');
                  setNotice('Passkey added.');
                  reload();
                })
              }
            >
              <Plus />
              Add passkey
            </button>
          </div>
        ) : (
          <small>Open HomeCore over HTTPS to register passkeys.</small>
        )}
      </section>

      <section className="stack">
        <h3 className="row">
          <KeyRound />
          {hasPassword ? 'Change or remove password' : 'Optional backup password'}
        </h3>
        {hasPassword && (
          <label>
            Current password
            <input
              type="password"
              autoComplete="current-password"
              value={currentPw}
              onChange={(e) => setCurrentPw(e.target.value)}
            />
          </label>
        )}
        <label>
          New password {passkeys.length > 0 && hasPassword ? '(leave blank to switch to passkey-only)' : '(min 8 chars)'}
          <input
            type="password"
            autoComplete="new-password"
            value={newPw}
            onChange={(e) => setNewPw(e.target.value)}
          />
        </label>
        <div className="row wrap">
          <button
            disabled={busy || (!hasPassword && newPw.length < 8)}
            onClick={() =>
              run(async () => {
                setNotice('');
                await api.setPassword({ current_password: currentPw, new_password: newPw });
                setCurrentPw('');
                setNewPw('');
                setNotice(newPw ? 'Password saved.' : 'Password removed (passkey-only).');
                reload();
              })
            }
          >
            {newPw ? 'Save password' : 'Remove password'}
          </button>
        </div>
      </section>

      {user.role === 'admin' && (
        <section className="stack">
          <div className="row between wrap">
            <h3 className="row">
              <Users />
              Household users
            </h3>
            <span className="chip">{users.data?.users.length ?? 0} total</span>
          </div>
          {(users.data?.users ?? []).map((u) => (
            <div key={u.id} className="row between card pad">
              <div className="grow">
                <b>
                  {u.display_name} <code>({u.username})</code>
                </b>
                <small>
                  {u.role} · {u.passkey_count} passkey{u.passkey_count === 1 ? '' : 's'}
                  {u.has_password ? ' · password' : ' · passkey-only'}
                </small>
              </div>
              {u.id !== user.id && (
                <button
                  className="act-danger"
                  disabled={busy}
                  title={`Remove ${u.username}`}
                  onClick={() =>
                    run(async () => {
                      setNotice('');
                      await api.deleteUser(u.id);
                      setNotice(`Removed ${u.username}.`);
                      reload();
                    })
                  }
                >
                  <Trash2 />
                </button>
              )}
            </div>
          ))}
          <form
            className="stack card pad"
            onSubmit={(e) => {
              e.preventDefault();
              run(async () => {
                setNotice('');
                await api.createUser({
                  username: memberUsername,
                  display_name: memberDisplay,
                  password: memberPassword,
                  role: memberRole,
                });
                setMemberUsername('');
                setMemberDisplay('');
                setMemberPassword('');
                setMemberRole('member');
                setNotice('Household member created.');
                reload();
              });
            }}
          >
            <b>Add household user (Username + Password)</b>
            <label>
              Username
              <input required minLength={2} value={memberUsername} onChange={(e) => setMemberUsername(e.target.value)} />
            </label>
            <label>
              Display name
              <input value={memberDisplay} onChange={(e) => setMemberDisplay(e.target.value)} />
            </label>
            <label>
              Password (min 8 chars)
              <input
                type="password"
                required
                minLength={8}
                autoComplete="new-password"
                value={memberPassword}
                onChange={(e) => setMemberPassword(e.target.value)}
              />
            </label>
            <label>
              Role
              <select value={memberRole} onChange={(e) => setMemberRole(e.target.value as 'member' | 'admin')}>
                <option value="member">Member</option>
                <option value="admin">Admin</option>
              </select>
            </label>
            <button className="act-primary" disabled={busy}>
              <Plus />
              Create user
            </button>
          </form>
        </section>
      )}
    </Sheet>
  );
}
