import { useState } from 'react';
import { Container, HeartPulse, LifeBuoy, RefreshCw } from 'lucide-react';
import { api, type Manifest, type User } from '../../api';
import { partitionModules } from '../../client';
import { Badge, CopyButton, Notice, useResource } from '../shared';

interface Props {
  user: User;
  manifest: Manifest;
  live: boolean;
}

const core = 'docker exec -it homecore-core-1 /app/homecore auth ';

export function SystemSection({ user, manifest, live }: Props) {
  const [rev, bump] = useState(0);
  const health = useResource(
    'health',
    async () => {
      const started = performance.now();
      const reply = await api.health();
      return { ...reply, ms: Math.max(1, Math.round(performance.now() - started)) };
    },
    rev,
  );
  const { installed, active } = partitionModules(manifest.modules);
  const healthy = active.filter((m) => m.healthy).length;
  const docker = !!manifest.docker_available;
  const recovery = [
    { label: 'List users and how they sign in', command: core + 'list-users' },
    {
      label: 'Create a one-time passkey recovery link (valid 15 minutes)',
      command: core + 'reset-passkey --username ' + user.username,
    },
    {
      label: 'Set a temporary emergency password',
      command: core + 'reset-password --username ' + user.username,
    },
    {
      label: 'Remove all passkeys of a user and sign them out everywhere',
      command: core + 'clear-passkeys --username ' + user.username,
    },
  ];

  return (
    <>
      <section className="card">
        <div className="cardHead">
          <span className="ico">
            <HeartPulse />
          </span>
          <div className="grow">
            <h2>Core</h2>
            <small>The framework every module runs on: sign-in, approvals, search, events and this interface.</small>
          </div>
          <button className="act-secondary" onClick={() => bump((n) => n + 1)}>
            <RefreshCw />
            Check again
          </button>
        </div>
        <dl className="facts grid">
          <div>
            <dt>Health</dt>
            <dd>
              {health.error ? (
                <Badge tone="danger">
                  <i className="dot" />
                  Unreachable
                </Badge>
              ) : health.data ? (
                <Badge tone={health.data.status === 'ok' ? 'positive' : 'warning'}>
                  <i className="dot" />
                  {health.data.status === 'ok' ? 'Healthy' : health.data.status}
                </Badge>
              ) : (
                <Badge tone="neutral">Checking…</Badge>
              )}
            </dd>
          </div>
          <div>
            <dt>Response time</dt>
            <dd>{health.data ? health.data.ms + ' ms' : '—'}</dd>
          </div>
          <div>
            <dt>Live updates</dt>
            <dd>
              <Badge tone={live ? 'positive' : 'warning'}>
                <i className="dot" />
                {live ? 'WebSocket connected' : 'Reconnecting…'}
              </Badge>
            </dd>
          </div>
          <div>
            <dt>Modules</dt>
            <dd>
              {installed.length} installed · {active.length} active · {healthy} healthy
            </dd>
          </div>
          <div>
            <dt>Service</dt>
            <dd>
              <code>{health.data?.service ?? 'homecore-core'}</code>
            </dd>
          </div>
          <div>
            <dt>Address</dt>
            <dd>
              <code>{location.host}</code>
            </dd>
          </div>
        </dl>
        {health.error && <Notice tone="danger">The health check failed: {health.error}</Notice>}
      </section>

      <section className="card">
        <div className="cardHead">
          <span className="ico">
            <Container />
          </span>
          <div className="grow">
            <h2>Docker orchestrator</h2>
            <small>
              {docker
                ? 'Core pulls, starts, updates and removes module containers through the Docker engine.'
                : 'Core can’t reach the Docker engine, so it can’t manage module containers itself.'}
            </small>
          </div>
          <Badge tone={docker ? 'positive' : 'warning'}>
            <i className="dot" />
            {docker ? 'Ready' : 'Not connected'}
          </Badge>
        </div>
        {!docker && (
          <>
            {manifest.docker_error && (
              <div className="command">
                <code>{manifest.docker_error}</code>
              </div>
            )}
            <div className="steps">
              <b>To let Core manage modules</b>
              <small>
                Mount the Docker socket into the Core container, then restart Core. In a Compose file that is one line
                under <code>volumes:</code>
              </small>
              <div className="command">
                <code>- /var/run/docker.sock:/var/run/docker.sock</code>
                <CopyButton text="- /var/run/docker.sock:/var/run/docker.sock" />
              </div>
              <small>
                Prefer not to mount it? Start the modules with Compose instead. They work the same; you just control
                them from the host rather than from here.
              </small>
            </div>
          </>
        )}
      </section>

      <section className="card">
        <div className="cardHead">
          <span className="ico">
            <LifeBuoy />
          </span>
          <div className="grow">
            <h2>Account recovery</h2>
            <small>
              Lost a passkey or locked out? Run these on the machine that hosts HomeCore. They need shell access, never
              a browser session.
            </small>
          </div>
        </div>
        <ul className="commands">
          {recovery.map((item) => (
            <li key={item.command}>
              <small>{item.label}</small>
              <div className="command">
                <code>{item.command}</code>
                <CopyButton text={item.command} />
              </div>
            </li>
          ))}
        </ul>
        <small className="footnote">
          <code>homecore-core-1</code> is the default container name. Use <code>docker ps</code> to find yours if it
          differs.
        </small>
      </section>
    </>
  );
}
