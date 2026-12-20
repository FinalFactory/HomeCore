import { useState } from 'react';
import { Container, HeartPulse, LifeBuoy, RefreshCw } from 'lucide-react';
import { api, type Manifest, type User } from '../../api';
import {
  defaultCoreContainer,
  formatUptime,
  isContainer,
  partitionModules,
  recoveryCommands,
  validContainerName,
} from '../../client';
import { Badge, CopyButton, Notice, useResource } from '../shared';

interface Props {
  user: User;
  manifest: Manifest;
  live: boolean;
}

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
  const [container, setContainer] = useState(defaultCoreContainer);
  const { installed, active } = partitionModules(manifest.modules);
  const healthy = active.filter((m) => m.healthy).length;
  const docker = !!manifest.docker_available;
  const managed = installed.filter((m) => isContainer(m) && m.container);
  const running = managed.filter((m) => m.container!.state === 'running').length;
  // The health check is the fresher of the two; the manifest covers the time before it answers.
  const version = health.data?.version ?? manifest.version;
  const uptime = formatUptime(health.data?.uptime_seconds ?? manifest.uptime_seconds);
  const goVersion = health.data?.go_version ?? manifest.go_version;
  const containerOk = validContainerName(container);

  return (
    <>
      <section className="card">
        <div className="cardHead">
          <span className="ico">
            <HeartPulse />
          </span>
          <div className="grow">
            <h2 className="row wrap">
              Core
              {version && <span className="tag">v{version}</span>}
            </h2>
            <small>The framework every module runs on: sign-in, approvals, search, events and this interface.</small>
          </div>
          <button className="act-secondary" onClick={() => bump((n) => n + 1)}>
            <RefreshCw />
            Check again
          </button>
        </div>
        <dl className="facts grid">
          <div>
            <dt>Version</dt>
            <dd>
              <b>{version ? 'v' + version : '—'}</b>
            </dd>
          </div>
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
            <dt>Uptime</dt>
            <dd>{uptime || '—'}</dd>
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
            <dt>Built with</dt>
            <dd>{goVersion ? <code>{goVersion}</code> : '—'}</dd>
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
            <h2>Docker Engine</h2>
            <small>
              {docker
                ? 'Core pulls, starts, updates and removes module containers through the Docker engine.'
                : 'Core can’t reach the Docker engine, so it can’t manage module containers itself.'}
            </small>
          </div>
          <Badge tone={docker ? 'positive' : 'warning'}>
            <i className="dot" />
            {docker ? 'Connected' : 'Not connected'}
          </Badge>
        </div>
        {docker && (
          <dl className="facts grid">
            <div>
              <dt>Module containers</dt>
              <dd>{managed.length}</dd>
            </div>
            <div>
              <dt>Running</dt>
              <dd>
                <Badge tone={managed.length && running === managed.length ? 'positive' : 'neutral'}>
                  <i className="dot" />
                  {running} of {managed.length}
                </Badge>
              </dd>
            </div>
            <div>
              <dt>Stopped</dt>
              <dd>{managed.length - running}</dd>
            </div>
          </dl>
        )}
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
                <CopyButton text="- /var/run/docker.sock:/var/run/docker.sock" label="Copy the volume line" />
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
            <h2>Recovery commands</h2>
            <small>
              Lost a passkey or locked out? Run these on the machine that hosts HomeCore. They need shell access, never
              a browser session.
            </small>
          </div>
        </div>
        <div className="addRow">
          <label className="field grow">
            <span>Core container name</span>
            <input
              spellCheck={false}
              autoComplete="off"
              aria-invalid={!containerOk}
              value={container}
              onChange={(e) => setContainer(e.target.value)}
            />
            <small className={containerOk ? '' : 'bad'}>
              {containerOk ? (
                <>
                  The commands below use this name. <code>docker ps</code> on the host shows yours.
                </>
              ) : (
                <>
                  That isn’t a name Docker accepts, so the commands use <code>{defaultCoreContainer}</code>.
                </>
              )}
            </small>
          </label>
        </div>
        <ul className="commands">
          {recoveryCommands(container, user.username).map((item) => (
            <li key={item.label}>
              <small>{item.label}</small>
              <div className="command">
                <code>{item.command}</code>
                <CopyButton text={item.command} label={'Copy: ' + item.label} />
              </div>
            </li>
          ))}
        </ul>
      </section>
    </>
  );
}
