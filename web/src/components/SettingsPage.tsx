import type { ReactNode } from 'react';
import { Boxes, Sparkles, Palette, ServerCog, UserRound, Users } from 'lucide-react';
import type { ActiveSkin, Manifest, User } from '../api';
import { adminSections, frameable, hrefFor, routeFor, type CoreSection, type Route } from '../client';
import type { Scheme, SkinManifest } from '../skin';
import { ModuleFrame } from './ModuleFrame';
import { ModuleIcon, Notice } from './shared';
import { AssistantSettings } from './settings/Assistant';
import { AccountSection } from './settings/Account';
import { AppearanceSection } from './settings/Appearance';
import { ModulesSection } from './settings/Modules';
import { SystemSection } from './settings/System';
import { UsersSection } from './settings/Users';

type SettingsRoute = Extract<Route, { page: 'settings' }>;

interface Props {
  user: User;
  route: SettingsRoute;
  navigate: (route: Route) => void;
  manifest: Manifest;
  active: ActiveSkin;
  skins?: SkinManifest[];
  skinsError?: string;
  chooseSkin: (skin: SkinManifest, scheme: Scheme) => void;
  skinBusy: boolean;
  retrySkins: () => void;
  live: boolean;
  refresh: () => void;
  logout: () => void;
}

const core: Record<CoreSection, { label: string; icon: ReactNode; about: string }> = {
  account: {
    label: 'Account & Security',
    icon: <UserRound />,
    about: 'Your profile, passkeys and password, and the devices signed in as you.',
  },
  appearance: {
    label: 'Appearance & Skins',
    icon: <Palette />,
    about: 'How HomeCore and its modules look.',
  },
  users: {
    label: 'Household Users',
    icon: <Users />,
    about: 'The people who share this HomeCore.',
  },
  modules: {
    label: 'Modules & Store',
    icon: <Boxes />,
    about: 'Install, update, configure and inspect what runs on your HomeCore.',
  },
  assistant: {
    label: 'AI Assistant',
    icon: <Sparkles />,
    about: 'Set the provider, API keys and approval policy for this household.',
  },
  system: {
    label: 'System & Engine',
    icon: <ServerCog />,
    about: 'Core’s version and health, the Docker engine and account recovery.',
  },
};

export function SettingsPage(props: Props) {
  const { user, route, navigate, manifest } = props;
  const admin = user.role === 'admin';
  const moduleSections = frameable(manifest.settings_sections);
  const groups: { label: string; items: { route: SettingsRoute; label: string; icon: ReactNode; warn?: boolean }[] }[] = [
    {
      label: 'Personal',
      items: (['account', 'appearance'] as const).map((section) => ({
        route: { page: 'settings', section },
        label: core[section].label,
        icon: core[section].icon,
      })),
    },
  ];
  if (admin)
    groups.push({
      label: 'Administration',
      items: adminSections.map((section) => ({
        route: { page: 'settings', section },
        label: core[section].label,
        icon: core[section].icon,
      })),
    });
  if (moduleSections.length)
    groups.push({
      label: 'Modules',
      items: moduleSections.map((section) => ({
        route: { page: 'settings', section: 'module', moduleId: section.module_id },
        label: section.label,
        icon: <ModuleIcon name={section.icon} />,
        warn: !section.healthy,
      })),
    });

  // Members who follow a link to an admin section land on their own account.
  const shown: SettingsRoute =
    route.section !== 'module' && adminSections.includes(route.section) && !admin
      ? { page: 'settings', section: 'account' }
      : route;
  const current = hrefFor(shown);
  const moduleSection =
    shown.section === 'module' ? moduleSections.find((s) => s.module_id === shown.moduleId) : undefined;

  return (
    <div className="settings">
      <aside className="settingsNav" aria-label="Settings">
        <h1>Settings</h1>
        {groups.map((group) => (
          <div key={group.label} className="group">
            <div className="label">{group.label}</div>
            {group.items.map((item) => {
              const href = hrefFor(item.route);
              return (
                <button
                  key={href}
                  className={href === current ? 'active' : ''}
                  aria-current={href === current ? 'page' : undefined}
                  onClick={() => navigate(item.route)}
                >
                  {item.icon}
                  <span className="clip grow">{item.label}</span>
                  {item.warn && <i className="dot amber" title="Not responding" />}
                </button>
              );
            })}
          </div>
        ))}
        {manifest.version && <small className="buildInfo">HomeCore v{manifest.version}</small>}
      </aside>

      <label className="settingsPicker">
        <span className="label">Settings</span>
        <select
          aria-label="Settings section"
          value={current}
          onChange={(e) => navigate(routeFor(e.target.value))}
        >
          {groups.map((group) => (
            <optgroup key={group.label} label={group.label}>
              {group.items.map((item) => (
                <option key={hrefFor(item.route)} value={hrefFor(item.route)}>
                  {item.label}
                </option>
              ))}
            </optgroup>
          ))}
        </select>
      </label>

      {shown.section === 'module' ? (
        moduleSection ? (
          <div className="settingsFrame">
            <ModuleFrame
              key={moduleSection.path}
              src={moduleSection.path}
              title={moduleSection.label + ' settings'}
              healthy={moduleSection.healthy}
              retry={props.refresh}
              manage={admin ? () => navigate({ page: 'settings', section: 'modules' }) : undefined}
            />
          </div>
        ) : (
          <div className="settingsPane">
            <div className="paneBody">
              <Notice tone="info">
                This module has no settings here right now. It may have been stopped or removed.
              </Notice>
            </div>
          </div>
        )
      ) : (
        <div className="settingsPane" key={shown.section}>
          <div className="paneBody">
            <header className="paneHead">
              <h1>{core[shown.section].label}</h1>
              <p>{core[shown.section].about}</p>
            </header>
            {shown.section === 'account' && <AccountSection user={user} logout={props.logout} />}
            {shown.section === 'appearance' && (
              <AppearanceSection
                skins={props.skins}
                skinsError={props.skinsError}
                active={props.active}
                choose={props.chooseSkin}
                busy={props.skinBusy}
                retry={props.retrySkins}
              />
            )}
            {shown.section === 'users' && <UsersSection user={user} />}
            {shown.section === 'modules' && (
              <ModulesSection
                modules={manifest.modules}
                nav={manifest.nav}
                dockerAvailable={manifest.docker_available}
                dockerError={manifest.docker_error}
                refresh={props.refresh}
                navigate={navigate}
              />
            )}
            {shown.section === 'assistant' && admin && <AssistantSettings />}
            {shown.section === 'system' && <SystemSection user={user} manifest={manifest} live={props.live} />}
          </div>
        </div>
      )}
    </div>
  );
}
