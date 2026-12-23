import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import type { NavEntry, NavSection } from '../components/layout/nav';
import { Alert } from '../components/ui';
import { api } from './api';
import { useI18n } from './i18n';

/**
 * The paid modules' admin pages (docs/modules.md). The open tree has none: the
 * private modules build lays each module's pages over this tree at
 * src/modules/<key>/index.tsx (default export: a PanelModule) when it builds
 * the package with modules. This file only finds them; the open build finds
 * nothing and shows no module menu or route.
 */
export interface PanelModule {
  /** the entitlement key (the server's module, internal/modules) */
  key: string;
  /** its menu entries, in the section "Modules" (paths below /m/<key>) */
  nav: NavEntry[];
  /** its menu entries in the reseller panel (optional; a module with Accounts on the server) */
  resellerNav?: NavEntry[];
  /**
   * its pages: path without the leading slash (e.g. "m/hello"); shown to the team only, unless `accounts`
   * opens the page to every signed-in account (resellers too; the server's Module.Accounts)
   */
  routes: { path: string; element: ReactNode; accounts?: boolean }[];
}

const found = import.meta.glob<{ default: PanelModule }>('../modules/*/index.tsx', { eager: true });

/** The modules of this build (none in the open one). */
export const panelModules: PanelModule[] = Object.values(found).map((m) => m.default).sort((a, b) => a.key.localeCompare(b.key));

/** The menu section of the modules, when the build has any. */
export function moduleNavSections(): NavSection[] {
  const items = panelModules.flatMap((m) => m.nav);
  return items.length ? [{ label: 'admin.nav_section_modules', accent: 'amber', items }] : [];
}

/** The reseller panel's menu section of the modules, when a module has reseller entries. */
export function moduleResellerNavSections(): NavSection[] {
  const items = panelModules.flatMap((m) => m.resellerNav ?? []);
  return items.length ? [{ label: 'admin.nav_section_modules', accent: 'amber', items }] : [];
}

interface ModulesState { edition: 'open' | 'modules'; modules: { key: string; title: string; active: boolean; until?: string }[] }

/** GET /api/admin/modules: the modules of this build and whether each runs now. */
export function useModules() {
  return useQuery({ queryKey: ['modules'], queryFn: () => api<ModulesState>('GET', '/api/admin/modules'), staleTime: 60_000 });
}

/**
 * A module page's frame: its content only while the signed entitlement lists
 * the module; otherwise a note (the server refuses the module's API then too).
 */
export function ModuleGate({ moduleKey, children }: { moduleKey: string; children: ReactNode }) {
  const { t } = useI18n();
  const q = useModules();
  if (!q.data) return null;
  if (!q.data.modules.find((m) => m.key === moduleKey)?.active) {
    return <Alert tone="info" title={t('admin.mod_not_active_title')}>{t('admin.mod_not_active_desc')}</Alert>;
  }
  return <>{children}</>;
}
