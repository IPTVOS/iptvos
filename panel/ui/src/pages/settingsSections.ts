import { useMemo } from 'react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { SETTINGS_INDEX } from './settingsIndex';

/** The sections of the Settings page by name, and those this account sees (`shown`). */
export function useSettingsSections() {
  const { t } = useI18n();
  const { can, isOwner } = useAuth();
  const logos = can('channels', 'read'); // the logo library is part of the channels (its API too)
  const shop = can('billing', 'read');
  return useMemo(() => {
    const labels: Record<string, string> = {
      general: t('admin.settings_general'), 'status-page': t('admin.set_status_page'), account: t('admin.hql_nav'), 'reseller-groups': t('admin.reseller_groups'), shop: t('admin.nav_shop_settings'), domains: t('admin.settings_tab_domains'), integrations: t('admin.settings_tab_integrations'),
      streaming: t('admin.settings_tab_streaming'), playlist: t('admin.settings_tab_playlist'), stb: t('admin.settings_tab_stb'), logos: t('admin.settings_tab_logos'), transcoding: t('admin.tc_title'),
      protection: t('admin.sec_group_protection'), origin: t('admin.or_nav'), countries: t('admin.sec_tab_countries'), 'blocked-ips': t('admin.sec_tab_ips'), 'blocked-networks': t('admin.sec_tab_asns'),
      'never-block': t('admin.sec_tab_allow'), 'user-agents': t('admin.sec_tab_uas'), bans: t('admin.sec_tab_bans'), networks: t('admin.sec_tab_networks'),
      mail: t('admin.settings_tab_mail'), notify: t('admin.settings_tab_notify'), system: t('admin.set_system'), data: t('admin.settings_tab_data'),
      changed: t('admin.set_changed'), transfer: t('admin.set_transfer'),
    };
    const shown = Object.keys(labels).filter((x) => ((x !== 'logos' && x !== 'transcoding') || logos) && (x !== 'shop' || shop) && (x !== 'account' || isOwner));
    return { label: (x: string) => labels[x] ?? x, shown };
  }, [t, logos, shop, isOwner]);
}

/** A hit of the settings search: a section (l = '') or a labelled setting in it. */
export interface SettingHit { s: string; l: string; label: string }

/** Sections and settings whose name contains q (two letters or more), in the sections shown. */
export function findSettings(q: string, sections: readonly string[], sectionLabel: (s: string) => string, t: (k: string) => string, max = 12): SettingHit[] {
  const n = q.trim().toLowerCase();
  if (n.length < 2) return [];
  const seen = new Set<string>();
  const out: SettingHit[] = [];
  for (const s of sections) { // a section by its name: open it
    const label = sectionLabel(s);
    if (label.toLowerCase().includes(n)) { out.push({ s, l: '', label }); seen.add(s + label); }
  }
  for (const e of SETTINGS_INDEX) {
    if (out.length >= max) break;
    if (!sections.includes(e.s)) continue; // a section this account does not see (Logos without channel rights)
    const label = t(e.l);
    const hay = `${label} ${e.k ?? ''} ${sectionLabel(e.s)}`.toLowerCase();
    if (!hay.includes(n) || seen.has(e.s + label)) continue;
    seen.add(e.s + label);
    out.push({ s: e.s, l: e.l, label });
  }
  return out;
}
