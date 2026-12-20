import type { ReactNode } from 'react';
import {
  ArrowRight,
  Boxes,
  CircleAlert,
  Container,
  HeartPulse,
  Home,
  Info,
  PackagePlus,
  ShieldCheck,
  TriangleAlert,
} from 'lucide-react';
import type { ApprovalItem, ModuleRecord, ModuleWidget, NavEntry, User, WidgetStatus } from '../api';
import {
  frameable,
  greeting,
  modulePath,
  moduleState,
  partitionModules,
  relativeTime,
  type Route,
  type Tone,
} from '../client';
import { hue } from '../skin';
import { Badge, ModuleIcon, Notice, Queue, tone } from './shared';
import { Landscape } from './Landscape';

interface Props {
  user: User;
  modules: ModuleRecord[];
  nav: NavEntry[];
  dockerAvailable?: boolean;
  widgets?: ModuleWidget[];
  widgetsError?: string;
  approvals: ApprovalItem[];
  live: boolean;
  navigate: (route: Route) => void;
  refresh: () => void;
}

const widgetStatus: Record<WidgetStatus, { label: string; tone: Tone }> = {
  ok: { label: 'Healthy', tone: 'positive' },
  degraded: { label: 'Degraded', tone: 'warning' },
  warning: { label: 'Warning', tone: 'warning' },
  error: { label: 'Error', tone: 'danger' },
  idle: { label: 'Idle', tone: 'neutral' },
};
const alertIcon = { info: Info, warning: TriangleAlert, error: CircleAlert };
const alertTone = { info: 'info', warning: 'warning', error: 'danger' } as const;

interface Card {
  id: string;
  title: string;
  icon?: string;
  state: { label: string; tone: Tone };
  summary?: string;
  updated?: string;
  widget?: ModuleWidget;
  action?: { label: string; route: Route };
}

/** One card per installed module: its own widget when it reports one, Core's view of it otherwise. */
function moduleCards({ modules, nav, widgets = [] }: Pick<Props, 'modules' | 'nav' | 'widgets'>, admin: boolean): Card[] {
  const { installed } = partitionModules(modules);
  const entries = frameable(nav);
  const open = (moduleId: string, label?: string, path?: string): Card['action'] => {
    const entry = entries.find((n) => n.module_id === moduleId);
    const target = modulePath(path, moduleId) ?? (entry && modulePath(entry.path, moduleId));
    return target && { label: label || 'Open ' + (entry?.label ?? 'module'), route: { page: 'module', ...target } };
  };
  const cards: Card[] = [];
  const reported = new Set<string>();
  for (const widget of widgets) {
    if (reported.has(widget.module_id)) continue;
    reported.add(widget.module_id);
    const status = widgetStatus[widget.status] ?? widgetStatus.idle;
    cards.push({
      id: widget.module_id,
      title: widget.title,
      icon: widget.icon ?? entries.find((n) => n.module_id === widget.module_id)?.icon,
      state: { label: widget.status_text || status.label, tone: status.tone },
      summary: widget.summary,
      updated: widget.updated_at,
      widget,
      action: open(widget.module_id, widget.action_label, widget.action_path),
    });
  }
  for (const m of installed) {
    if (reported.has(m.id)) continue;
    const needsAdmin = m.status !== 'active' || !m.healthy;
    cards.push({
      id: m.id,
      title: m.name,
      icon: entries.find((n) => n.module_id === m.id)?.icon ?? m.manifest.ui?.nav_items?.[0]?.icon,
      state: moduleState(m),
      summary: m.description,
      action:
        needsAdmin && admin
          ? { label: 'Manage module', route: { page: 'settings', section: 'modules' } }
          : needsAdmin
            ? undefined
            : open(m.id),
    });
  }
  return cards;
}

function Tile({
  icon,
  value,
  label,
  hint,
  color,
  onClick,
}: {
  icon: ReactNode;
  value: ReactNode;
  label: string;
  hint: string;
  color: string;
  onClick?: () => void;
}) {
  const body = (
    <>
      <span className="ico" style={tone(color)}>
        {icon}
      </span>
      <span className="grow">
        <small>{label}</small>
        <strong>{value}</strong>
        <small className="hint clip">{hint}</small>
      </span>
    </>
  );
  return onClick ? (
    <button className="tile" onClick={onClick}>
      {body}
    </button>
  ) : (
    <div className="tile">{body}</div>
  );
}

function WidgetCard({ card, index, navigate }: { card: Card; index: number; navigate: Props['navigate'] }) {
  const { widget } = card;
  const updated = relativeTime(card.updated);
  return (
    <article className={'card widget tone-' + card.state.tone}>
      <header>
        <span className="ico" style={tone(hue(index))}>
          <ModuleIcon name={card.icon} />
        </span>
        <div className="grow">
          <h3 className="clip">{card.title}</h3>
          <small className="clip">{updated ? 'Updated ' + updated : card.id}</small>
        </div>
        <Badge tone={card.state.tone}>
          <i className="dot" />
          {card.state.label}
        </Badge>
      </header>
      {card.summary && <p className="summary">{card.summary}</p>}
      {!!widget?.metrics?.length && (
        <dl className="metrics">
          {widget.metrics.slice(0, 6).map((metric, i) => (
            <div key={metric.label + i} className={'tone-' + (metric.tone ?? 'default')}>
              <dt>{metric.label}</dt>
              <dd>{metric.value}</dd>
            </div>
          ))}
        </dl>
      )}
      {!!widget?.alerts?.length && (
        <ul className="alerts">
          {widget.alerts.map((alert, i) => {
            const Icon = alertIcon[alert.level] ?? Info;
            return (
              <li key={i} className={'tone-' + (alertTone[alert.level] ?? 'info')}>
                <Icon />
                <span>{alert.message}</span>
              </li>
            );
          })}
        </ul>
      )}
      {card.action && (
        <footer>
          <button className="act-secondary sm" onClick={() => navigate(card.action!.route)}>
            {card.action.label}
            <ArrowRight />
          </button>
        </footer>
      )}
    </article>
  );
}

export function HomeDashboard(props: Props) {
  const { user, modules, dockerAvailable, approvals, widgetsError, live, navigate, refresh } = props;
  const admin = user.role === 'admin';
  const now = new Date();
  const { installed, catalog, active } = partitionModules(modules);
  const healthy = active.filter((m) => m.healthy).length;
  const pending = approvals.filter((a) => a.status === 'pending').length;
  const cards = moduleCards(props, admin);
  const attention = cards.filter((c) => c.state.tone === 'warning' || c.state.tone === 'danger').length;
  const moduleNames = Object.fromEntries(modules.map((m) => [m.id, m.name]));
  const store: Route = { page: 'settings', section: 'modules' };

  const queue = <Queue items={approvals} refresh={refresh} moduleNames={moduleNames} />;

  return (
    <div className="page home">
      <section className="hero">
        <Landscape />
        <div className="label row">
          <Home />
          HomeCore
          <span aria-hidden="true">/</span>
          {now.toLocaleDateString(undefined, { weekday: 'short', day: 'numeric', month: 'short' })}
        </div>
        <h1>
          {greeting(now.getHours())}, {user.display_name.split(' ')[0]}.
        </h1>
        <div className="pills">
          {installed.length === 0 ? (
            <span className="pill tone-info">
              <i className="dot" />
              Ready for your first module
            </span>
          ) : attention ? (
            <span className="pill tone-warning">
              <i className="dot" />
              {attention} {attention === 1 ? 'module needs' : 'modules need'} attention
            </span>
          ) : (
            <span className="pill tone-positive">
              <i className="dot" />
              All systems healthy
            </span>
          )}
          {pending > 0 && (
            <button className="pill tone-warning" onClick={() => navigate({ page: 'approvals' })}>
              <ShieldCheck />
              {pending} pending {pending === 1 ? 'approval' : 'approvals'}
            </button>
          )}
          <span className={'pill tone-' + (live ? 'neutral' : 'warning')}>
            <i className="dot" />
            {live ? 'Live' : 'Reconnecting…'}
          </span>
        </div>
      </section>

      <section className="card tiles" aria-label="Core status">
        <Tile
          icon={<Boxes />}
          color={hue(0)}
          label="Active modules"
          value={active.length}
          hint={!installed.length ? 'None installed yet' : installed.length === active.length ? 'All installed modules active' : installed.length + ' installed'}
          onClick={admin ? () => navigate(store) : undefined}
        />
        <Tile
          icon={<HeartPulse />}
          color={healthy === active.length ? 'var(--success)' : 'var(--warning)'}
          label="Healthy"
          value={active.length ? healthy + ' / ' + active.length : '—'}
          hint={active.length ? 'Passing Core health checks' : 'No modules to check yet'}
          onClick={admin ? () => navigate(store) : undefined}
        />
        <Tile
          icon={<ShieldCheck />}
          color={pending ? 'var(--warning)' : hue(1)}
          label="Pending approvals"
          value={pending}
          hint={pending ? 'Waiting for your decision' : 'Nothing waiting'}
          onClick={() => navigate({ page: 'approvals' })}
        />
        <Tile
          icon={<Container />}
          color={dockerAvailable ? hue(5) : 'var(--warning)'}
          label="Docker engine"
          value={dockerAvailable ? 'Ready' : 'Not connected'}
          hint={dockerAvailable ? 'Core manages module containers' : 'External / Compose mode'}
          onClick={admin ? () => navigate({ page: 'settings', section: 'system' }) : undefined}
        />
      </section>

      {pending > 0 && queue}

      {cards.length ? (
        <section aria-labelledby="modules-heading">
          <div className="sectionHead">
            <h2 id="modules-heading">Modules</h2>
            <span className="count">{cards.length}</span>
            {admin && (
              <button className="link end" onClick={() => navigate(store)}>
                Manage modules
                <ArrowRight />
              </button>
            )}
          </div>
          {widgetsError && (
            <Notice tone="warning">Module status couldn’t be loaded ({widgetsError}). Showing Core’s own health checks.</Notice>
          )}
          <div className="widgets">
            {cards.map((card, index) => (
              <WidgetCard key={card.id} card={card} index={index} navigate={navigate} />
            ))}
          </div>
        </section>
      ) : (
        <section className="empty">
          <span className="ico">
            <PackagePlus />
          </span>
          <h2>Your HomeCore is ready</h2>
          <p>
            Core gives you sign-in, approvals, search and this dashboard. Everything else arrives as a module
            {catalog.length ? ' — ' + list(catalog.map((m) => m.name)) + ', or one you bring yourself.' : ', from the store or one you bring yourself.'}
          </p>
          {admin ? (
            <button className="act-primary" onClick={() => navigate(store)}>
              <PackagePlus />
              Open Modules &amp; Store
            </button>
          ) : (
            <small>Ask a household admin to install modules in Settings → Modules &amp; Store.</small>
          )}
        </section>
      )}

      {pending === 0 && queue}
    </div>
  );
}

/** "Mail, Calendar and Sorter" for the first few names, "… and 2 more" beyond that. */
function list(names: string[]) {
  const shown = names.slice(0, 3);
  const rest = names.length - shown.length;
  if (rest > 0) return shown.join(', ') + ' and ' + rest + ' more';
  return shown.length > 1 ? shown.slice(0, -1).join(', ') + ' and ' + shown[shown.length - 1] : shown[0];
}
