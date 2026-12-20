import { useState } from 'react';
import { UserPlus, Users } from 'lucide-react';
import { api, type User } from '../../api';
import { hue } from '../../skin';
import { Badge, ConfirmRemove, Notice, Segmented, tone, useAction, useResource } from '../shared';

type Role = 'member' | 'admin';

export function UsersSection({ user }: { user: User }) {
  const [rev, bump] = useState(0);
  const users = useResource('users', api.listUsers, rev);
  const { busy, run, error } = useAction();
  const [notice, setNotice] = useState('');
  const [adding, setAdding] = useState(false);
  const people = users.data?.users ?? [];
  const done = (message: string) => {
    setNotice(message);
    bump((n) => n + 1);
  };

  return (
    <>
      {notice && <Notice tone="positive">{notice}</Notice>}
      {users.error && (
        <Notice tone="danger">
          Couldn’t load household users ({users.error}).{' '}
          <button className="link" onClick={() => bump((n) => n + 1)}>
            Retry
          </button>
        </Notice>
      )}
      <section className="card">
        <div className="cardHead">
          <span className="ico">
            <Users />
          </span>
          <div className="grow">
            <h2>Household</h2>
            <small>Everyone who can sign in to this HomeCore.</small>
          </div>
          <Badge tone="neutral">
            {people.length} {people.length === 1 ? 'person' : 'people'}
          </Badge>
          {!adding && (
            <button className="act-primary" onClick={() => setAdding(true)}>
              <UserPlus />
              Add user
            </button>
          )}
        </div>
        {error}
        {!users.data && !users.error && <p className="quiet">Loading household users…</p>}
        <ul className="rows">
          {people.map((u, i) => (
            <li key={u.id}>
              <span className="avatar" style={tone(hue(i))}>
                {(u.display_name || u.username).slice(0, 1).toUpperCase()}
              </span>
              <div className="grow">
                <b className="row">
                  <span className="clip">{u.display_name || u.username}</span>
                  {u.id === user.id && <span className="tag">You</span>}
                </b>
                <small>
                  <code>@{u.username}</code> · Joined{' '}
                  {new Date(u.created_at).toLocaleDateString(undefined, { day: 'numeric', month: 'short', year: 'numeric' })}
                </small>
              </div>
              <div className="tags">
                <Badge tone={u.role === 'admin' ? 'accent' : 'neutral'}>{u.role === 'admin' ? 'Admin' : 'Member'}</Badge>
                <Badge tone="neutral">
                  {u.has_password ? (u.passkey_count ? 'Password + passkey' : 'Password') : 'Passkey-only'}
                </Badge>
                <Badge tone={u.passkey_count ? 'positive' : 'neutral'}>
                  {u.passkey_count} {u.passkey_count === 1 ? 'passkey' : 'passkeys'}
                </Badge>
              </div>
              {u.id !== user.id ? (
                <ConfirmRemove
                  label={'Remove ' + u.username}
                  disabled={busy}
                  onConfirm={() =>
                    run(async () => {
                      await api.deleteUser(u.id);
                      done('Removed ' + (u.display_name || u.username) + '.');
                    })
                  }
                />
              ) : (
                <span className="iconSpacer" aria-hidden="true" />
              )}
            </li>
          ))}
        </ul>
      </section>

      {adding && (
        <AddUser
          close={() => setAdding(false)}
          created={(name) => {
            setAdding(false);
            done(name + ' can now sign in. They can add a passkey under Account & Security.');
          }}
        />
      )}
    </>
  );
}

function AddUser({ close, created }: { close: () => void; created: (name: string) => void }) {
  const { busy, run, error } = useAction();
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [role, setRole] = useState<Role>('member');
  return (
    <section className="card">
      <div className="cardHead">
        <span className="ico">
          <UserPlus />
        </span>
        <div className="grow">
          <h2>Add household user</h2>
          <small>They sign in with this username and password, then add their own passkey.</small>
        </div>
      </div>
      {error}
      <form
        className="formGrid"
        onSubmit={(e) => {
          e.preventDefault();
          run(async () => {
            await api.createUser({ username: username.trim(), display_name: displayName.trim(), password, role });
            created(displayName.trim() || username.trim());
          });
        }}
      >
        <label className="field">
          <span>Username</span>
          <input
            required
            minLength={2}
            autoFocus
            autoCapitalize="none"
            autoComplete="off"
            spellCheck={false}
            placeholder="e.g. anna"
            value={username}
            onChange={(e) => setUsername(e.target.value)}
          />
        </label>
        <label className="field">
          <span>Display name</span>
          <input placeholder="e.g. Anna" maxLength={80} value={displayName} onChange={(e) => setDisplayName(e.target.value)} />
        </label>
        <label className="field">
          <span>Password</span>
          <input
            type="password"
            required
            minLength={8}
            autoComplete="new-password"
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
          <small>At least 8 characters.</small>
        </label>
        <div className="field">
          <span id="role-label">Role</span>
          <Segmented
            label="Role"
            value={role}
            onChange={setRole}
            options={[
              { value: 'member', label: 'Member' },
              { value: 'admin', label: 'Admin' },
            ]}
          />
          <small>
            {role === 'admin'
              ? 'Admins also manage users, modules and the system.'
              : 'Members use the installed modules and manage their own account.'}
          </small>
        </div>
        <div className="formActions span">
          <button type="button" className="act-secondary" onClick={close}>
            Cancel
          </button>
          <button className="act-primary" disabled={busy}>
            <UserPlus />
            Create user
          </button>
        </div>
      </form>
    </section>
  );
}
