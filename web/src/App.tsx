import { useEffect, useState, useCallback } from 'react';
import {
  Home, Mail, Puzzle, ShieldCheck, Search, Plus, RefreshCw,
  Send, Star, Archive, Trash2, LogOut, CheckCircle2, AlertTriangle, Inbox
} from 'lucide-react';
import {
  api, AuthStatus, MailAccount, MailMessage, ModuleRecord, ApprovalItem
} from './api';

type Page = 'mail' | 'accounts' | 'modules' | 'approvals';

export default function App() {
  const [auth, setAuth] = useState<AuthStatus | null>(null);
  const [authErr, setAuthErr] = useState('');
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');

  const [page, setPage] = useState<Page>('mail');
  const [wsLive, setWsLive] = useState(false);

  // Mail state
  const [accounts, setAccounts] = useState<MailAccount[]>([]);
  const [selectedAccount, setSelectedAccount] = useState<string>('');
  const [mailView, setMailView] = useState<string>('inbox');
  const [query, setQuery] = useState('');
  const [messages, setMessages] = useState<MailMessage[]>([]);
  const [activeMsg, setActiveMsg] = useState<MailMessage | null>(null);
  const [composeOpen, setComposeOpen] = useState(false);
  const [composeForm, setComposeForm] = useState({ account_id: '', to: '', subject: '', body_plain: '', in_reply_to: '' });

  // Add Account modal
  const [addAccOpen, setAddAccOpen] = useState(false);
  const [accForm, setAccForm] = useState({
    provider: 'gmail',
    label: '',
    email_address: '',
    color: '#4f7cff',
    imap_host: 'imap.gmail.com',
    imap_port: 993,
    smtp_host: 'smtp.gmail.com',
    smtp_port: 465,
    username: '',
    password: '',
    sync_mode: 'two_way',
  });

  // Modules & Approvals
  const [modules, setModules] = useState<ModuleRecord[]>([]);
  const [dockerAvailable, setDockerAvailable] = useState(false);
  const [approvals, setApprovals] = useState<ApprovalItem[]>([]);
  const [banner, setBanner] = useState('');

  const refreshAuth = useCallback(async () => {
    try {
      setAuth(await api.authStatus());
    } catch (e) {
      setAuthErr((e as Error).message);
    }
  }, []);

  const refreshMail = useCallback(async () => {
    try {
      const [accRes, msgRes] = await Promise.all([
        api.mail.listAccounts(),
        api.mail.listMessages({ q: query, account_id: selectedAccount, view: mailView }),
      ]);
      setAccounts(accRes.accounts);
      setMessages(msgRes.messages);
    } catch {
      // Mail module may be starting up
    }
  }, [query, selectedAccount, mailView]);

  const refreshSystem = useCallback(async () => {
    try {
      const [mRes, aRes] = await Promise.all([api.listModules(), api.listApprovals()]);
      setModules(mRes.modules);
      setDockerAvailable(mRes.docker_available);
      setApprovals(aRes.approvals);
    } catch {
      // ignore transient errors
    }
  }, []);

  useEffect(() => {
    refreshAuth();
  }, [refreshAuth]);

  useEffect(() => {
    if (!auth?.authenticated) return;
    refreshMail();
    refreshSystem();

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const ws = new WebSocket(`${proto}//${window.location.host}/api/ws`);
    ws.onopen = () => setWsLive(true);
    ws.onclose = () => setWsLive(false);
    ws.onmessage = () => {
      refreshMail();
      refreshSystem();
    };
    return () => ws.close();
  }, [auth?.authenticated, refreshMail, refreshSystem]);

  async function handleAuthSubmit(e: React.FormEvent) {
    e.preventDefault();
    setAuthErr('');
    try {
      if (auth?.needs_setup) {
        await api.setup({ username, display_name: displayName || username, password });
      } else {
        await api.login({ username, password, device_name: 'web-browser' });
      }
      await refreshAuth();
    } catch (err) {
      setAuthErr((err as Error).message);
    }
  }

  async function openMessage(msg: MailMessage) {
    try {
      const full = await api.mail.getMessage(msg.id);
      setActiveMsg(full);
      if (!msg.is_read) {
        await api.mail.patchMessage(msg.id, { is_read: true });
        refreshMail();
      }
    } catch (err) {
      setBanner((err as Error).message);
    }
  }

  async function handleAddAccount(e: React.FormEvent) {
    e.preventDefault();
    try {
      await api.mail.createAccount(accForm);
      setAddAccOpen(false);
      setAccForm({ ...accForm, label: '', email_address: '', username: '', password: '' });
      setBanner('Account added — IMAP IDLE worker started.');
      refreshMail();
    } catch (err) {
      setBanner((err as Error).message);
    }
  }

  async function handleSendMail(e: React.FormEvent) {
    e.preventDefault();
    try {
      await api.mail.send({
        account_id: composeForm.account_id || accounts[0]?.id || '',
        to: composeForm.to.split(',').map((s) => s.trim()).filter(Boolean),
        subject: composeForm.subject,
        body_plain: composeForm.body_plain,
        in_reply_to: composeForm.in_reply_to || undefined,
      });
      setComposeOpen(false);
      setComposeForm({ account_id: '', to: '', subject: '', body_plain: '', in_reply_to: '' });
      setBanner('Sent directly via account SMTP (valid SPF/DKIM/DMARC).');
      refreshMail();
    } catch (err) {
      setBanner((err as Error).message);
    }
  }

  function openReply(msg: MailMessage) {
    setComposeForm({
      account_id: msg.account_id,
      to: msg.from_addr,
      subject: msg.subject.startsWith('Re:') ? msg.subject : `Re: ${msg.subject}`,
      body_plain: '',
      in_reply_to: msg.message_id_hdr || '',
    });
    setComposeOpen(true);
  }

  if (!auth) {
    return <div className="auth-wrap"><p>Connecting to HomeCore…</p></div>;
  }

  if (!auth.authenticated) {
    return (
      <div className="auth-wrap">
        <form className="auth-card" onSubmit={handleAuthSubmit}>
          <h1>{auth.needs_setup ? 'Welcome to HomeCore' : 'Sign in to HomeCore'}</h1>
          <p>
            {auth.needs_setup
              ? 'Create your household admin account to initialize the encrypted vault and module manager.'
              : 'Enter your household credentials.'}
          </p>
          {authErr && <div className="error-box">{authErr}</div>}
          <div className="field">
            <label>Username</label>
            <input className="input" value={username} onChange={(e) => setUsername(e.target.value)} required autoFocus />
          </div>
          {auth.needs_setup && (
            <div className="field">
              <label>Display Name</label>
              <input className="input" value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="Optional" />
            </div>
          )}
          <div className="field">
            <label>Password (min 8 chars)</label>
            <input className="input" type="password" value={password} onChange={(e) => setPassword(e.target.value)} required />
          </div>
          <button className="btn btn-primary" type="submit">
            {auth.needs_setup ? 'Create Admin Account' : 'Sign In'}
          </button>
        </form>
      </div>
    );
  }

  const pendingApprovals = approvals.filter((a) => a.status === 'pending').length;

  return (
    <div className="shell">
      <aside className="nav">
        <div className="brand">
          <div className="brand-title"><Home size={18} /> HomeCore</div>
          <span className={`ws-pill ${wsLive ? 'live' : ''}`}>{wsLive ? 'Live' : 'Offline'}</span>
        </div>

        <button className="btn btn-primary" onClick={() => {
          setComposeForm({ account_id: selectedAccount || accounts[0]?.id || '', to: '', subject: '', body_plain: '', in_reply_to: '' });
          setComposeOpen(true);
        }}>
          <Send size={14} /> Compose
        </button>

        <div className="nav-section">Workspace</div>
        <button className={`nav-item ${page === 'mail' && !selectedAccount && mailView === 'inbox' ? 'active' : ''}`}
          onClick={() => { setPage('mail'); setSelectedAccount(''); setMailView('inbox'); }}>
          <span className="nav-item-left"><Inbox size={15} /><span>Unified Inbox</span></span>
        </button>
        <button className={`nav-item ${page === 'mail' && mailView === 'starred' ? 'active' : ''}`}
          onClick={() => { setPage('mail'); setSelectedAccount(''); setMailView('starred'); }}>
          <span className="nav-item-left"><Star size={15} /><span>Starred</span></span>
        </button>
        <button className={`nav-item ${page === 'mail' && mailView === 'sent' ? 'active' : ''}`}
          onClick={() => { setPage('mail'); setSelectedAccount(''); setMailView('sent'); }}>
          <span className="nav-item-left"><Send size={15} /><span>Sent</span></span>
        </button>

        <div className="nav-section">Accounts ({accounts.length})</div>
        {accounts.map((acc) => (
          <button key={acc.id}
            className={`nav-item ${page === 'mail' && selectedAccount === acc.id ? 'active' : ''}`}
            onClick={() => { setPage('mail'); setSelectedAccount(acc.id); setMailView('inbox'); }}>
            <span className="nav-item-left">
              <span className="dot" style={{ background: acc.color }} />
              <span>{acc.label}</span>
            </span>
            {acc.unread_count > 0 && <span className="mono">{acc.unread_count}</span>}
          </button>
        ))}

        <div className="nav-section">Platform</div>
        <button className={`nav-item ${page === 'accounts' ? 'active' : ''}`} onClick={() => setPage('accounts')}>
          <span className="nav-item-left"><Mail size={15} /><span>Mail Accounts</span></span>
        </button>
        <button className={`nav-item ${page === 'modules' ? 'active' : ''}`} onClick={() => { setPage('modules'); refreshSystem(); }}>
          <span className="nav-item-left"><Puzzle size={15} /><span>Modules &amp; Store</span></span>
          <span className="mono">{modules.length}</span>
        </button>
        <button className={`nav-item ${page === 'approvals' ? 'active' : ''}`} onClick={() => { setPage('approvals'); refreshSystem(); }}>
          <span className="nav-item-left"><ShieldCheck size={15} /><span>Approvals</span></span>
          {pendingApprovals > 0 && <span className="mono">{pendingApprovals}</span>}
        </button>

        <div className="nav-foot">
          <div style={{ fontSize: 12, color: 'var(--muted)', padding: '0 6px' }}>
            Signed in as <strong>{auth.user?.display_name}</strong>
          </div>
          <button className="btn btn-sm" onClick={async () => { await api.logout(); refreshAuth(); }}>
            <LogOut size={13} /> Sign Out
          </button>
        </div>
      </aside>

      <main className="main">
        <header className="topbar">
          <div className="search-wrap">
            <Search size={15} color="var(--muted)" />
            <input
              placeholder='Substring search across all accounts (e.g. "Holz" → "Holzleiste")…'
              value={query}
              onChange={(e) => { setQuery(e.target.value); setPage('mail'); }}
            />
          </div>
          <div style={{ display: 'flex', gap: 8 }}>
            <button className="btn btn-sm" onClick={() => { refreshMail(); refreshSystem(); }}>
              <RefreshCw size={13} /> Sync
            </button>
            <button className="btn btn-primary btn-sm" onClick={() => setAddAccOpen(true)}>
              <Plus size={14} /> Add Account
            </button>
          </div>
        </header>

        {banner && (
          <div style={{ padding: '8px 18px', background: 'var(--surface-2)', borderBottom: '1px solid var(--border)', display: 'flex', justifyContent: 'space-between', fontSize: 12.5 }}>
            <span>{banner}</span>
            <button className="btn btn-sm" onClick={() => setBanner('')}>Dismiss</button>
          </div>
        )}

        {page === 'mail' && (
          <div className="mail-grid">
            <div className="mail-list">
              {messages.length === 0 ? (
                <div style={{ padding: 28, textAlign: 'center', color: 'var(--muted)' }}>
                  {accounts.length === 0
                    ? 'No email accounts yet. Click "Add Account" to connect Gmail or a custom domain.'
                    : 'No messages match this view.'}
                </div>
              ) : (
                messages.map((m) => (
                  <div key={m.id}
                    className={`mail-row ${!m.is_read ? 'unread' : ''} ${activeMsg?.id === m.id ? 'selected' : ''}`}
                    onClick={() => openMessage(m)}>
                    <div className="mail-row-top">
                      <span className="mail-sender">{m.from_name || m.from_addr}</span>
                      <span className="mail-time">{new Date(m.received_at).toLocaleDateString()}</span>
                    </div>
                    <div className="mail-subj">{m.subject || '(no subject)'}</div>
                    <div className="mail-snip">{m.snippet}</div>
                    <div className="pill-row">
                      <span className="pill">
                        <span className="dot" style={{ background: m.account_color }} />
                        {m.account_email}
                      </span>
                      {m.labels?.map((lbl) => <span key={lbl} className="pill">#{lbl}</span>)}
                    </div>
                  </div>
                ))
              )}
            </div>

            <div className="mail-reader">
              {!activeMsg ? (
                <div style={{ margin: 'auto', color: 'var(--muted)' }}>Select a message to read</div>
              ) : (
                <>
                  <div className="reader-hdr">
                    <h2>{activeMsg.subject || '(no subject)'}</h2>
                    <div style={{ fontSize: 12.5, color: 'var(--muted)' }}>
                      <div><strong>From:</strong> {activeMsg.from_name ? `${activeMsg.from_name} <${activeMsg.from_addr}>` : activeMsg.from_addr}</div>
                      <div><strong>To:</strong> {activeMsg.to_addrs?.join(', ')} &middot; <span className="mono">via {activeMsg.account_email}</span></div>
                    </div>
                    <div className="reader-actions">
                      <button className="btn btn-primary btn-sm" onClick={() => openReply(activeMsg)}>
                        <Send size={13} /> Reply as {activeMsg.account_email}
                      </button>
                      <button className="btn btn-sm" onClick={async () => {
                        await api.mail.patchMessage(activeMsg.id, { is_starred: !activeMsg.is_starred });
                        refreshMail();
                      }}>
                        <Star size={13} /> {activeMsg.is_starred ? 'Unstar' : 'Star'}
                      </button>
                      <button className="btn btn-sm" onClick={async () => {
                        await api.mail.patchMessage(activeMsg.id, { is_archived: true });
                        setActiveMsg(null);
                        refreshMail();
                      }}>
                        <Archive size={13} /> Archive
                      </button>
                      <button className="btn btn-danger btn-sm" onClick={async () => {
                        await api.mail.patchMessage(activeMsg.id, { is_deleted: true });
                        setActiveMsg(null);
                        refreshMail();
                      }}>
                        <Trash2 size={13} /> Delete
                      </button>
                    </div>
                  </div>
                  {activeMsg.body_html ? (
                    <div className="reader-html" dangerouslySetInnerHTML={{ __html: activeMsg.body_html }} />
                  ) : (
                    <div className="reader-body">{activeMsg.body_plain || '(empty body)'}</div>
                  )}
                </>
              )}
            </div>
          </div>
        )}

        {page === 'accounts' && (
          <div className="page-pad">
            <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
              <div>
                <h2>Connected Mail Accounts</h2>
                <p style={{ color: 'var(--muted)', fontSize: 13 }}>Add an account once here — Desktop, Notebook, and Android immediately sync it.</p>
              </div>
              <button className="btn btn-primary" onClick={() => setAddAccOpen(true)}><Plus size={14} /> Add Account</button>
            </div>
            <div className="cards">
              {accounts.map((acc) => (
                <div className="card" key={acc.id}>
                  <div className="card-hdr">
                    <div>
                      <div style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                        <span className="dot" style={{ background: acc.color }} />
                        <strong>{acc.label}</strong>
                      </div>
                      <div className="mono" style={{ color: 'var(--muted)' }}>{acc.email_address}</div>
                    </div>
                    <span className="pill">{acc.sync_mode}</span>
                  </div>
                  <div className="perm-list">
                    <div>IMAP: <span className="mono">{acc.imap_host}:{acc.imap_port}</span> (IDLE)</div>
                    <div>SMTP: <span className="mono">{acc.smtp_host}:{acc.smtp_port}</span> (Direct)</div>
                    {acc.last_error && <div style={{ color: '#fca5a5' }}>Error: {acc.last_error}</div>}
                  </div>
                  <div style={{ display: 'flex', gap: 8, marginTop: 'auto' }}>
                    <button className="btn btn-sm" onClick={() => api.mail.syncAccount(acc.id)}>Sync Now</button>
                    <button className="btn btn-danger btn-sm" onClick={async () => { await api.mail.deleteAccount(acc.id); refreshMail(); }}>Remove</button>
                  </div>
                </div>
              ))}
            </div>
          </div>
        )}

        {page === 'modules' && (
          <div className="page-pad">
            <div>
              <h2>Modules &amp; Permission Inspector</h2>
              <p style={{ color: 'var(--muted)', fontSize: 13 }}>
                Docker Sibling Orchestrator: <strong>{dockerAvailable ? 'Connected' : 'External / Compose Mode'}</strong>. Every module must declare dependencies &amp; permissions in <span className="mono">module.yaml</span>.
              </p>
            </div>
            <div className="cards">
              {modules.map((m) => (
                <div className="card" key={m.id}>
                  <div className="card-hdr">
                    <div>
                      <strong>{m.name}</strong> <span className="mono" style={{ color: 'var(--muted)' }}>v{m.version}</span>
                      <div className="mono" style={{ color: 'var(--muted)' }}>{m.id}</div>
                    </div>
                    {m.healthy
                      ? <span className="tag-ok"><CheckCircle2 size={13} style={{ verticalAlign: 'middle' }} /> Healthy</span>
                      : <span className="tag-warn"><AlertTriangle size={13} style={{ verticalAlign: 'middle' }} /> {m.status}</span>}
                  </div>
                  <p style={{ fontSize: 12.5, color: 'var(--muted)' }}>{m.description}</p>
                  <div className="perm-list">
                    <div><strong>API:</strong> {(m.manifest.permissions?.api || []).join(', ') || 'none'}</div>
                    <div><strong>Publishes:</strong> {(m.manifest.permissions?.events?.publish || []).join(', ') || 'none'}</div>
                    <div><strong>Subscribes:</strong> {(m.manifest.permissions?.events?.subscribe || []).join(', ') || 'none'}</div>
                    <div><strong>Egress:</strong> {(m.manifest.permissions?.network?.egress || []).map((e) => e.description).join('; ') || 'isolated (no internet)'}</div>
                  </div>
                  {m.status === 'pending_approval' && (
                    <button className="btn btn-primary btn-sm" onClick={async () => { await api.approveModule(m.id); refreshSystem(); }}>
                      Approve Permissions &amp; Activate
                    </button>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}

        {page === 'approvals' && (
          <div className="page-pad">
            <div>
              <h2>Action Approval Queue</h2>
              <p style={{ color: 'var(--muted)', fontSize: 13 }}>High-impact LLM or rule proposals (Calendar events, deletes, external webhooks) wait here for 1-tap approval.</p>
            </div>
            {approvals.length === 0 ? (
              <div className="card" style={{ color: 'var(--muted)' }}>No pending approvals.</div>
            ) : (
              <div className="cards">
                {approvals.map((a) => (
                  <div className="card" key={a.id}>
                    <div className="card-hdr">
                      <strong>{a.title}</strong>
                      <span className="pill">{a.status}</span>
                    </div>
                    <p style={{ fontSize: 12.5, color: 'var(--muted)' }}>{a.description}</p>
                    <div className="mono" style={{ color: 'var(--muted)' }}>{a.module_id} · {a.action_type}</div>
                    {a.status === 'pending' && (
                      <div style={{ display: 'flex', gap: 8 }}>
                        <button className="btn btn-primary btn-sm" onClick={async () => { await api.resolveApproval(a.id, 'approved'); refreshSystem(); }}>Approve</button>
                        <button className="btn btn-danger btn-sm" onClick={async () => { await api.resolveApproval(a.id, 'rejected'); refreshSystem(); }}>Reject</button>
                      </div>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        )}
      </main>

      {addAccOpen && (
        <div className="modal-backdrop" onClick={() => setAddAccOpen(false)}>
          <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={handleAddAccount}>
            <h3>Add Email Account</h3>
            <div className="grid-2">
              <div className="field">
                <label>Provider Preset</label>
                <select className="input" value={accForm.provider} onChange={(e) => {
                  const p = e.target.value;
                  setAccForm({
                    ...accForm,
                    provider: p,
                    imap_host: p === 'gmail' ? 'imap.gmail.com' : '',
                    smtp_host: p === 'gmail' ? 'smtp.gmail.com' : '',
                  });
                }}>
                  <option value="gmail">Gmail (App Password)</option>
                  <option value="custom">Custom Domain (IMAP/SMTP)</option>
                </select>
              </div>
              <div className="field">
                <label>Sync Mode</label>
                <select className="input" value={accForm.sync_mode} onChange={(e) => setAccForm({ ...accForm, sync_mode: e.target.value })}>
                  <option value="two_way">Two-Way Sync (Default)</option>
                  <option value="two_way_keep_archive">Two-Way + Keep Local Archive</option>
                  <option value="pull_only">Pull Only</option>
                  <option value="pull_and_delete">Pull &amp; Delete Upstream</option>
                </select>
              </div>
            </div>
            <div className="grid-2">
              <div className="field">
                <label>Email Address</label>
                <input className="input" type="email" required value={accForm.email_address}
                  onChange={(e) => setAccForm({ ...accForm, email_address: e.target.value, username: e.target.value })} />
              </div>
              <div className="field">
                <label>Display Label</label>
                <input className="input" placeholder="e.g. Shop / Dev Gmail" value={accForm.label}
                  onChange={(e) => setAccForm({ ...accForm, label: e.target.value })} />
              </div>
            </div>
            <div className="grid-2">
              <div className="field">
                <label>IMAP Host</label>
                <input className="input" required value={accForm.imap_host} onChange={(e) => setAccForm({ ...accForm, imap_host: e.target.value })} />
              </div>
              <div className="field">
                <label>SMTP Host</label>
                <input className="input" required value={accForm.smtp_host} onChange={(e) => setAccForm({ ...accForm, smtp_host: e.target.value })} />
              </div>
            </div>
            <div className="grid-2">
              <div className="field">
                <label>Password / Gmail App Password</label>
                <input className="input" type="password" required value={accForm.password} onChange={(e) => setAccForm({ ...accForm, password: e.target.value })} />
              </div>
              <div className="field">
                <label>Badge Color</label>
                <input className="input" type="color" value={accForm.color} onChange={(e) => setAccForm({ ...accForm, color: e.target.value })} />
              </div>
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button className="btn" type="button" onClick={() => setAddAccOpen(false)}>Cancel</button>
              <button className="btn btn-primary" type="submit">Save &amp; Start IDLE Sync</button>
            </div>
          </form>
        </div>
      )}

      {composeOpen && (
        <div className="modal-backdrop" onClick={() => setComposeOpen(false)}>
          <form className="modal" onClick={(e) => e.stopPropagation()} onSubmit={handleSendMail}>
            <h3>Compose Email</h3>
            <div className="field">
              <label>Send From (Direct Account SMTP)</label>
              <select className="input" value={composeForm.account_id} onChange={(e) => setComposeForm({ ...composeForm, account_id: e.target.value })}>
                {accounts.map((a) => <option key={a.id} value={a.id}>{a.label} ({a.email_address})</option>)}
              </select>
            </div>
            <div className="field">
              <label>To (comma-separated)</label>
              <input className="input" required value={composeForm.to} onChange={(e) => setComposeForm({ ...composeForm, to: e.target.value })} />
            </div>
            <div className="field">
              <label>Subject</label>
              <input className="input" required value={composeForm.subject} onChange={(e) => setComposeForm({ ...composeForm, subject: e.target.value })} />
            </div>
            <div className="field">
              <label>Message</label>
              <textarea className="input" rows={7} required value={composeForm.body_plain} onChange={(e) => setComposeForm({ ...composeForm, body_plain: e.target.value })} />
            </div>
            <div style={{ display: 'flex', justifyContent: 'flex-end', gap: 8 }}>
              <button className="btn" type="button" onClick={() => setComposeOpen(false)}>Cancel</button>
              <button className="btn btn-primary" type="submit"><Send size={13} /> Send</button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
}
