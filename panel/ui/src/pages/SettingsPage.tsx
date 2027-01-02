import { useEffect, useState } from 'react';
import { useLocation } from 'react-router';
import { Activity, ArrowLeftRight, Ban, Bell, Bot, Clock, Database, EyeOff, Film, Globe, History, Image, Link2, Lock, Mail, Megaphone, Network, Plug, Radio, RotateCcw, Send, Settings2, ShieldCheck, ShieldPlus, Store, Tv, UserRound, Users, UsersRound } from 'lucide-react';
import { CountryRule, LineNetworks, SecurityListView, UserAgentSwitch, useSecurityCounts, type ListView } from './SecurityPage';
import { useI18n } from '../lib/i18n';
import { GUIDE_LANGUAGES, LANGUAGES, keptGuideLanguages } from '../lib/languages';
import { countryName } from '../lib/countries';
import { useAuth } from '../lib/auth';
import { useSaveSettings, useSendExpiryMails, useSettings } from '../lib/queries';
import { afterSave, changes, withEdits } from '../lib/edits';
import type { SettingsValues } from '../lib/types';
import { LogoLibraryCard } from './LogoLibraryCard';
import { TranscodeProfilesSection } from './TranscodeProfiles';
import { NumberField } from './NumberField';
import { DataSettings } from './DataSettings';
import { NotifySettings } from './NotifySettings';
import { MailSettings } from './MailSettings';
import { MailTemplates } from './MailTemplates';
import { AccessTextCard } from './AccessText';
import { TicketMailboxCard } from './TicketMailbox';
import { ServerSettings } from './ServerSettings';
import { IntegrationsSettings } from './IntegrationsSettings';
import { PortalSettings } from './PortalSettings';
import { AccessCodes } from './AccessCodes';
import { DomainsSettings } from './DomainsSettings';
import { OriginSettings } from './OriginSettings';
import { AltchaStats } from './AltchaStats';
import { LegacyUses, useLegacyUsage } from './LegacyUsage';
import { VpnSettings } from './VpnSettings';
import { ShopSettingsLinks } from './ShopSettingsLinks';
import { StreamingSettings } from './StreamingSettings';
import { StatusPageSettings } from './StatusPageSettings';
import { AccountLinkSettings } from './AccountLink';
import { ResellerGroupsSettings } from './resellers/ResellerGroupsSettings';
import { useResellerGroups } from '../lib/resellers';
import { useSettingsSections } from './settingsSections';
import { ChangedSettings, SettingsSearch, SettingsTransfer, SystemStatus, flashLabel, pageKeys } from './SettingsTools';

import {
  Alert, Button, Card, CardBody, CardGrid, CardHeader, Field, PageHeader, Skeleton, Switch, Textarea, useToast,
  Select, SubNav, InfoTip, TipPart, FormBar, MultiSelect, useLeaveGuard,
} from '../components/ui';

/** The countries whose age ratings a panel can choose: the ones it reads well (internal/tmdb/certification.go). */
const RATING_COUNTRIES = ['AU', 'BR', 'CA', 'DE', 'ES', 'FR', 'GB', 'IT', 'NL', 'TR', 'US'];

const TABS = ['general', 'integrations', 'domains', 'status-page', 'streaming', 'playlist', 'security', 'mail', 'notify', 'stb', 'logos', 'transcoding', 'data'] as const;
// Sections of the page's menu (#general, #protection …): the old tabs, the security sections, and the panel's own pages.
const EXTRA = ['shop', 'account', 'reseller-groups', 'system', 'changed', 'transfer'] as const;
type Extra = (typeof EXTRA)[number];
// Sections of the security tab; each has its own address (#protection, #blocked-ips …).
const SEC_SECTIONS = ['protection', 'origin', 'countries', 'blocked-ips', 'blocked-networks', 'never-block', 'user-agents', 'bans', 'networks'] as const;
type SecSection = (typeof SEC_SECTIONS)[number];
const SEC_LIST: Partial<Record<SecSection, ListView>> = { 'blocked-ips': 'ips', 'blocked-networks': 'asns', 'never-block': 'allow', 'user-agents': 'uas', bans: 'bans' };
type Tab = (typeof TABS)[number];
type Section = Exclude<Tab, 'security'> | SecSection | Extra;
const isSection = (h: string): h is Section => (TABS.includes(h as Tab) && h !== 'security') || SEC_SECTIONS.includes(h as SecSection) || EXTRA.includes(h as Extra);
const toSection = (h: string): Section => (h === 'security' ? 'protection' : isSection(h) ? h : 'general');
// Settings keys per tab, for the "unsaved" dot on the tab; keys that match no tab are on "general".
const TAB_KEYS: Partial<Record<Tab, RegExp>> = {
  playlist: /^(broadcast_message|expiry_notice_days|reseller_expiry_mail|playlist_|radio_type$|api_per_minute|legacy_)/,
  security: /^(altcha_enabled|bruteforce_|idle_timeout_min|customer_idle_timeout_min|share_|cf_mode|token_ttl_hours|bind_token_ip|vpn_block|vpn_detection)/, // vpn_block*: the VPN/proxy block of lines
  stb: /^(portal_|stb_|mag_portal_host$)/,
  streaming: /^(stream_ts_output|stream_check_seconds|health_|title_sync_hours)/, // the output format, stream health, title sync
  data: /^retain_/,
  'status-page': /^status_(page|check_minutes|outage_minutes|group_servers)$/, // the public status page (#187)
  integrations: /^(tmdb_rate|metadata_refresh_days)$/, // the TMDB card
};
const tabsOf = (k: string): Section[] => {
  const hits = (Object.keys(TAB_KEYS) as Tab[]).filter((tb) => TAB_KEYS[tb]!.test(k));
  if (/^country_/.test(k)) return ['countries']; // security sections with settings of their own
  if (k === 'ua_refuse_empty') return ['user-agents'];
  return (hits.length ? hits : ['general' as Tab]).flatMap((tb): Section[] => (tb === 'security' ? ['protection', 'origin'] : [tb]));
};

export function SettingsPage() {
  const { t, lang } = useI18n();
  const { canWrite, can, isOwner } = useAuth();
  // the logo library is part of the channels (its API too): shown with their right
  const logosOK = can('channels', 'read');
  const shopOK = can('billing', 'read');
  const sections = useSettingsSections();
  const sectionLabel = sections.label;
  const settings = useSettings();
  const save = useSaveSettings();
  const sendExpiry = useSendExpiryMails();
  const toast = useToast();
  const [edits, setEdits] = useState<Partial<SettingsValues>>({}); // only what was changed here (lib/edits.ts)
  const [error, setError] = useState<string | null>(null);
  const [section, setSectionState] = useState<Section>(() => toSection(location.hash.slice(1)));
  const setSection = (x: Section) => { setSectionState(x); history.replaceState(history.state, '', `#${x}`); };
  const secCounts = useSecurityCounts();
  const legacy = useLegacyUsage(section === 'playlist');
  const groups = useResellerGroups();
  // Links into the page (/settings#mail, the old #security …) also work while it is open.
  const loc = useLocation();
  useEffect(() => { const h = loc.hash.slice(1); if (h) setSectionState(toSection(h)); }, [loc.hash, loc.key]);
  // Integrations › Configure, Changed › its section, the search: a section of this page.
  const go = (to: string) => { setSection(toSection(to)); window.scrollTo({ top: 0 }); };
  const jump = (to: string, label: string) => { go(to); if (label) setTimeout(() => flashLabel(label), 250); };
  // a setting found with Ctrl/⌘ K: its label comes with the link
  const found = (loc.state as { setting?: string } | null)?.setting;
  const loaded = !!settings.data;
  useEffect(() => { if (!found || !loaded) return; const id = setTimeout(() => flashLabel(found), 250); return () => clearTimeout(id); }, [found, loaded, loc.key]);

  const patch = settings.data ? changes(settings.data.values, edits) : {};
  const dirtyKeys = Object.keys(patch) as (keyof SettingsValues)[];
  useLeaveGuard(dirtyKeys.length > 0);
  if (settings.isLoadingError) return <><PageHeader title={t('admin.nav_settings')} /><Alert tone="danger">{(settings.error as Error).message}</Alert></>;
  if (!settings.data) return <><PageHeader title={t('admin.nav_settings')} /><Skeleton className="h-96" /></>;

  const saved = settings.data.values;
  const v = withEdits(saved, edits);
  const dirtyTabs = new Set(dirtyKeys.flatMap(tabsOf));
  const dirtyIn = (x: Section) => x !== section && dirtyTabs.has(x);
  const setValues = (p: Record<string, unknown>) => setEdits((s) => changes(saved, { ...s, ...p } as Partial<SettingsValues>));
  const set = <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => setEdits((s) => changes(saved, { ...s, [k]: val } as Partial<SettingsValues>));
  const info = settings.data.info;
  const defs = settings.data.defaults as unknown as Record<string, unknown>;
  const changedCount = pageKeys(settings.data.keys ?? []).filter((k) => k in defs && JSON.stringify(v[k as keyof SettingsValues] ?? null) !== JSON.stringify(defs[k] ?? null)).length;
  const ro = !canWrite;

  const submit = async () => {
    setError(null);
    if (dirtyKeys.length === 0) return; // Enter in a card with its own save (e-mail, mailbox)
    try {
      await save.mutateAsync(patch); // the answer becomes the saved values
      setEdits((s) => afterSave(s, patch));
      toast(t('admin.saved'));
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <form onSubmit={(e) => { e.preventDefault(); submit(); }}>
      <PageHeader title={t('admin.nav_settings')} description={t('admin.settings_sub')}
        actions={<SettingsSearch sections={sections.shown} sectionLabel={sectionLabel} onPick={jump} />} />
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}

      <SubNav<Section> heading value={section} onChange={setSection} label={t('admin.nav_settings')} groups={[
        { label: t('admin.setg_panel'), items: [
          { value: 'general', label: t('admin.settings_general'), icon: <Settings2 />, alert: dirtyIn('general') },
          { value: 'domains', label: t('admin.settings_tab_domains'), icon: <Globe /> },
          { value: 'status-page', label: t('admin.set_status_page'), icon: <Activity />, alert: dirtyIn('status-page') },
          { value: 'reseller-groups', label: t('admin.reseller_groups'), icon: <UsersRound />, count: groups.data?.length },
          ...(shopOK ? [{ value: 'shop' as Section, label: t('admin.nav_shop_settings'), icon: <Store /> }] : []),
          ...(isOwner ? [{ value: 'account' as Section, label: t('admin.hql_nav'), icon: <UserRound /> }] : []),
          { value: 'integrations', label: t('admin.settings_tab_integrations'), icon: <Plug />, alert: dirtyIn('integrations') },
        ] },
        { label: t('admin.setg_streams'), items: [
          { value: 'streaming', label: t('admin.settings_tab_streaming'), icon: <Radio />, alert: dirtyIn('streaming') },
          { value: 'playlist', label: t('admin.settings_tab_playlist'), icon: <Link2 />, alert: dirtyIn('playlist') },
          { value: 'stb', label: t('admin.settings_tab_stb'), icon: <Tv />, alert: dirtyIn('stb') },
          ...(logosOK ? [{ value: 'logos' as Section, label: t('admin.settings_tab_logos'), icon: <Image /> }] : []),
          ...(logosOK ? [{ value: 'transcoding' as Section, label: t('admin.tc_title'), icon: <Film /> }] : []),
        ] },
        { label: t('admin.settings_tab_security'), items: [
          { value: 'protection', label: t('admin.sec_group_protection'), icon: <ShieldCheck />, alert: dirtyIn('protection') },
          { value: 'origin', label: t('admin.or_nav'), icon: <EyeOff />, alert: dirtyIn('origin') },
          { value: 'countries', label: t('admin.sec_tab_countries'), icon: <Globe />, alert: dirtyIn('countries') },
          { value: 'blocked-ips', label: t('admin.sec_tab_ips'), icon: <Ban />, count: secCounts.ips },
          { value: 'blocked-networks', label: t('admin.sec_tab_asns'), icon: <Network />, count: secCounts.asns },
          { value: 'never-block', label: t('admin.sec_tab_allow'), icon: <ShieldPlus />, count: secCounts.allow },
          { value: 'user-agents', label: t('admin.sec_tab_uas'), icon: <Bot />, count: secCounts.uas, alert: dirtyIn('user-agents') },
          { value: 'bans', label: t('admin.sec_tab_bans'), icon: <Clock />, count: secCounts.bans },
          { value: 'networks', label: t('admin.sec_tab_networks'), icon: <Network /> },
        ] },
        { label: t('admin.setg_messages'), items: [
          { value: 'mail', label: t('admin.settings_tab_mail'), icon: <Mail /> },
          { value: 'notify', label: t('admin.settings_tab_notify'), icon: <Bell /> },
        ] },
        { label: t('admin.setg_system'), items: [
          { value: 'system', label: t('admin.set_system'), icon: <Activity /> },
          { value: 'data', label: t('admin.settings_tab_data'), icon: <Database />, alert: dirtyIn('data') },
          { value: 'changed', label: t('admin.set_changed'), icon: <RotateCcw />, count: changedCount },
          { value: 'transfer', label: t('admin.set_transfer'), icon: <ArrowLeftRight /> },
        ] },
      ]}>
      <div data-settings-body>

      {section === 'general' && (
      <CardGrid>
        <ServerSettings v={v} set={set} ro={ro} info={info} />
        <Card>
          <CardHeader icon={<Users />} accent="violet" title={t('admin.set_card_lines')} description={t('admin.set_card_lines_sub')} />
          <CardBody className="space-y-5">
            <div className="flex items-end gap-2">
              <div className="grid flex-1 grid-cols-2 gap-4">
                <NumberField label={t('admin.trial_per_day')} hint={t('admin.zero_off')} value={v.trials_per_day} onChange={set('trials_per_day')} min={0} max={1000} suffix={t('admin.per_day')} disabled={ro} />
                <NumberField label={t('admin.trial_max_active')} hint={t('admin.trial_no_cap')} value={v.trials_max_active} onChange={set('trials_max_active')} min={0} max={10000} disabled={ro} />
              </div>
              <InfoTip label={t('admin.or_info')} title={t('admin.trial_lines')} align="end" className="mb-7">
                <TipPart label={t('admin.or_tip_does')}>{t('admin.trial_set_does')}</TipPart>
                <TipPart label={t('admin.or_tip_brings')}>{t('admin.trial_set_brings')}</TipPart>
                <TipPart label={t('admin.or_tip_rec')}>{t('admin.trial_set_rec')}</TipPart>
              </InfoTip>
            </div>
            <Switch checked={v.registration_enabled} onChange={set('registration_enabled')} disabled={ro}
              label={t('admin.set_registration')} description={t('admin.set_registration_desc')} />
            <Field label={t('admin.set_register_group')} hint={t('admin.set_register_group_hint')}>
              {(id) => (
                <Select id={id} value={v.register_group_id ?? 0} disabled={ro} onChange={(e) => set('register_group_id')(Number(e.target.value))}>
                  <option value={0}>{t('admin.set_register_group_default')}</option>
                  {(groups.data ?? []).map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
                </Select>
              )}
            </Field>
            <Switch checked={v.reseller_api} onChange={set('reseller_api')} disabled={ro}
              label={t('admin.set_reseller_api')} description={t('admin.set_reseller_api_desc')} />
            <NumberField label={t('admin.set_credit_refund')} hint={t('admin.set_credit_refund_hint')} value={v.credit_refund_minutes}
              onChange={set('credit_refund_minutes')} min={0} max={1440} suffix={t('admin.minutes')} disabled={ro} />
            <NumberField label={t('admin.set_plan_grace')} hint={t('admin.set_plan_grace_hint')} value={v.plan_grace_days}
              onChange={set('plan_grace_days')} min={0} max={30} suffix={t('admin.days')} disabled={ro} />
            <Field label={t('admin.set_default_adult_mode')} hint={t(`admin.adult_mode_${v.default_adult_mode || 'allow'}_hint`)}>
              {(id) => (
                <Select id={id} value={v.default_adult_mode || 'allow'} disabled={ro}
                  onChange={(e) => set('default_adult_mode')(e.target.value as SettingsValues['default_adult_mode'])}>
                  {(['allow', 'pin', 'hide'] as const).map((m) => <option key={m} value={m}>{t(`admin.adult_mode_${m}`)}</option>)}
                </Select>
              )}
            </Field>
          </CardBody>
        </Card>
        {/* paired by height (#149): server with lines, access codes with the catalogue */}
        <AccessCodes v={v} />
        <Card>
          <CardHeader icon={<Globe />} accent="teal" title={t('admin.set_card_catalogue')} description={t('admin.set_card_catalogue_sub')} />
          <CardBody className="space-y-5">
            <Switch checked={v.epg_auto_map} onChange={set('epg_auto_map')} disabled={ro}
              label={t('admin.set_epg_auto_map')} description={t('admin.set_epg_auto_map_desc')} />
            <Field label={t('admin.set_epg_languages')} hint={t('admin.set_epg_languages_hint')}>
              {() => (
                <MultiSelect disabled={ro} placeholder={t('admin.set_epg_languages_none')} removeLabel={t('admin.remove')}
                  options={GUIDE_LANGUAGES.map(([, label], i) => ({ id: i, label }))}
                  value={keptGuideLanguages(v.epg_languages).map((c) => GUIDE_LANGUAGES.findIndex(([code]) => code === c)).filter((i) => i >= 0)}
                  onChange={(ids) => set('epg_languages')(ids.map((i) => GUIDE_LANGUAGES[i][0]).join(','))} />
              )}
            </Field>
            <Field label={t('admin.set_content_language')} hint={t('admin.set_content_language_hint')}>
              {(id) => (
                <Select id={id} value={v.default_content_language ?? ''} disabled={ro}
                  onChange={(e) => set('default_content_language')(e.target.value)}>
                  <option value="">{t('admin.cat_lang_library')}</option>
                  {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
                </Select>
              )}
            </Field>
            <Field label={t('admin.set_vod_listing')} hint={t(`admin.vod_listing_${v.vod_listing || 'each'}_hint`)}>
              {(id) => (
                <Select id={id} value={v.vod_listing || 'each'} disabled={ro}
                  onChange={(e) => set('vod_listing')(e.target.value as SettingsValues['vod_listing'])}>
                  {(['each', 'work'] as const).map((m) => <option key={m} value={m}>{t(`admin.vod_listing_${m}`)}</option>)}
                </Select>
              )}
            </Field>
            <Field label={t('admin.set_rating_country')} hint={t('admin.set_rating_country_hint')}>
              {(id) => (
                <Select id={id} value={v.rating_country ?? ''} disabled={ro} onChange={(e) => set('rating_country')(e.target.value)}>
                  <option value="">{t('admin.rating_country_auto')}</option>
                  {RATING_COUNTRIES.map((c) => <option key={c} value={c}>{countryName(c, lang)} ({c})</option>)}
                </Select>
              )}
            </Field>
          </CardBody>
        </Card>
      </CardGrid>
      )}

      {section === 'playlist' && (
      <CardGrid>

        <Card>
          <CardHeader icon={<Megaphone />} accent="orange" title={t('admin.msg_title')} description={t('admin.msg_sub')} />
          <CardBody className="space-y-5">
            <Field label={t('admin.msg_broadcast')} hint={t('admin.msg_broadcast_hint', { n: 500 - v.broadcast_message.length })}>
              {(id) => <Textarea id={id} rows={2} maxLength={500} value={v.broadcast_message} disabled={ro} onChange={(e) => set('broadcast_message')(e.target.value)} placeholder={t('admin.msg_broadcast_placeholder')} />}
            </Field>
            <NumberField label={t('admin.msg_expiry_days')} hint={t('admin.msg_expiry_days_hint')} value={v.expiry_notice_days} onChange={set('expiry_notice_days')} min={0} max={60} suffix={t('admin.days')} disabled={ro} />
            <Switch checked={v.reseller_expiry_mail} onChange={set('reseller_expiry_mail')} disabled={ro} label={t('admin.msg_reseller_mail')} description={t('admin.msg_reseller_mail_desc')} />
            {!ro && (
              <Button size="sm" icon={<Send />} loading={sendExpiry.isPending}
                onClick={() => sendExpiry.mutateAsync().then((r) => toast(t('admin.msg_sent', { n: r.sent })), (e) => toast((e as Error).message, 'error'))}>
                {t('admin.msg_send_now')}
              </Button>
            )}
          </CardBody>
        </Card>

        <Card>
          <CardHeader icon={<Lock />} accent="teal" title={t('admin.settings_playlist')} description={t('admin.settings_playlist_sub')} />
          <CardBody className="space-y-5">
            <Switch checked={v.playlist_enabled} onChange={set('playlist_enabled')} disabled={ro} label={t('admin.set_playlist')} description={t('admin.set_playlist_desc')} />
            <Switch checked={v.playlist_library} onChange={set('playlist_library')} disabled={ro || !v.playlist_enabled} label={t('admin.set_playlist_library')} description={t('admin.set_playlist_library_desc')} />
            <Switch checked={v.radio_type} onChange={set('radio_type')} disabled={ro} label={t('admin.set_radio_type')} description={t('admin.set_radio_type_desc')} />
            <Field label={t('admin.set_playlist_links')} hint={t(`admin.set_playlist_links_${v.playlist_links || 'play'}`)}>
              {(id) => (
                <Select id={id} value={v.playlist_links || 'play'} disabled={ro} onChange={(e) => set('playlist_links')(e.target.value as SettingsValues['playlist_links'])}>
                  <option value="play">{t('admin.playlist_links_play')}</option>
                  <option value="legacy">{t('admin.playlist_links_legacy')}</option>
                  <option value="token">{t('admin.playlist_links_token')}</option>
                </Select>
              )}
            </Field>
            <Field label={t('admin.set_playlist_url_style')} hint={t(`admin.set_playlist_url_style_${v.playlist_url_style || 'xui'}`)}>
              {(id) => (
                <Select id={id} value={v.playlist_url_style || 'xui'} disabled={ro} onChange={(e) => set('playlist_url_style')(e.target.value as SettingsValues['playlist_url_style'])}>
                  <option value="xui">{t('admin.playlist_url_style_xui')}</option>
                  <option value="legacy">{t('admin.playlist_url_style_legacy')}</option>
                </Select>
              )}
            </Field>
            <div className="grid gap-4 sm:grid-cols-2">
              <NumberField label={t('admin.set_playlist_per_hour')} hint={t('admin.zero_off')} value={v.playlist_per_hour} onChange={set('playlist_per_hour')} min={0} max={10000} suffix={t('admin.per_line_hour')} disabled={ro} />
              <NumberField label={t('admin.set_api_per_minute')} hint={t('admin.zero_off')} value={v.api_per_minute} onChange={set('api_per_minute')} min={0} max={100000} suffix={t('admin.per_ip_minute')} disabled={ro} />
            </div>
          </CardBody>
        </Card>

        <AccessTextCard className="col-span-full" />

        <Card className="col-span-full">
          <CardHeader icon={<History />} accent="slate" title={t('admin.legacy_title')} description={t('admin.legacy_sub')} />
          <CardBody className="space-y-5">
            <div className="grid items-start gap-x-8 gap-y-5 md:grid-cols-2">
              <Switch checked={v.legacy_panel_api} onChange={set('legacy_panel_api')} disabled={ro} label={t('admin.legacy_panel_api')}
                description={<>{t('admin.legacy_panel_api_desc')}<br /><LegacyUses usage={legacy.data} name="panel_api" /></>} />
              <Switch checked={v.legacy_enigma2} onChange={set('legacy_enigma2')} disabled={ro} label={t('admin.legacy_enigma2')}
                description={<>{t('admin.legacy_enigma2_desc')}<br /><LegacyUses usage={legacy.data} name="enigma2" /></>} />
              <Switch checked={v.legacy_epg_path} onChange={set('legacy_epg_path')} disabled={ro} label={t('admin.legacy_epg_path')}
                description={<>{t('admin.legacy_epg_path_desc')}<br /><LegacyUses usage={legacy.data} name="epg_path" /></>} />
              <Switch checked={v.legacy_player_path} onChange={set('legacy_player_path')} disabled={ro} label={t('admin.legacy_player_path')}
                description={<>{t('admin.legacy_player_path_desc')}<br /><LegacyUses usage={legacy.data} name="player_path" /></>} />
            </div>
            <p className="text-xs text-muted">{t('admin.legacy_uses_hint')}</p>
          </CardBody>
        </Card>
      </CardGrid>
      )}

      {/* the security sections (each its own menu entry) */}
      {section === 'protection' && (
      <div className="space-y-5">
        <Card>
          <CardHeader icon={<Bot />} accent="blue" title={<span className="flex items-center gap-2">{t('admin.altcha_title')}
            <InfoTip label={t('admin.or_info')} title={t('admin.altcha_title')}>
              <TipPart label={t('admin.or_tip_does')}>{t('admin.altcha_does')}</TipPart>
              <TipPart label={t('admin.or_tip_brings')}>{t('admin.altcha_brings')}</TipPart>
              <TipPart label={t('admin.or_tip_rec')}>{t('admin.altcha_rec')}</TipPart>
            </InfoTip></span>} description={t('admin.altcha_sub')} />
          <CardBody className="space-y-4">
            <Switch checked={v.altcha_enabled} onChange={set('altcha_enabled')} disabled={ro} label={t('admin.altcha_on')} description={t('admin.altcha_on_desc')} />
            <AltchaStats />
          </CardBody>
        </Card>
        <Card>
          <CardHeader icon={<ShieldCheck />} accent="green" title={t('admin.settings_bruteforce')} description={t('admin.settings_bruteforce_sub')} />
          <CardBody className="grid gap-4 sm:grid-cols-2">
            <NumberField label={t('admin.set_bf_max')} hint={t('admin.zero_off')} value={v.bruteforce_max} onChange={set('bruteforce_max')} min={0} max={1000} suffix={t('admin.per_15_min')} disabled={ro} />
            <NumberField label={t('admin.set_bf_ban')} value={v.bruteforce_ban_minutes} onChange={set('bruteforce_ban_minutes')} min={1} max={10080} suffix={t('admin.minutes')} disabled={ro} />
            <NumberField label={t('admin.set_idle_panel')} hint={t('admin.set_idle_hint')} value={v.idle_timeout_min} onChange={set('idle_timeout_min')} min={0} max={1440} suffix={t('admin.minutes')} disabled={ro} />
            <NumberField label={t('admin.set_idle_customer')} hint={t('admin.set_idle_hint')} value={v.customer_idle_timeout_min} onChange={set('customer_idle_timeout_min')} min={0} max={1440} suffix={t('admin.minutes')} disabled={ro} />
          </CardBody>
        </Card>
        <Card>
          <CardHeader icon={<Users />} accent="violet" title={t('admin.share_title')} description={t('admin.share_sub')} />
          <CardBody className="grid gap-4 sm:grid-cols-3">
            <NumberField label={t('admin.share_max_ips')} hint={t('admin.zero_off')} value={v.share_max_ips} onChange={set('share_max_ips')} min={0} max={1000} suffix={t('admin.per_24h')} disabled={ro} />
            <NumberField label={t('admin.share_max_countries')} hint={t('admin.zero_off')} value={v.share_max_countries} onChange={set('share_max_countries')} min={0} max={250} suffix={t('admin.per_24h')} disabled={ro} />
            <Field label={t('admin.share_action')} hint={t(`admin.share_action_${v.share_action}_hint`)}>
              {(id) => (
                <Select id={id} value={v.share_action} disabled={ro} onChange={(e) => set('share_action')(e.target.value as SettingsValues['share_action'])}>
                  <option value="notify">{t('admin.share_action_notify')}</option>
                  <option value="disable">{t('admin.share_action_disable')}</option>
                </Select>
              )}
            </Field>
          </CardBody>
        </Card>
        <VpnSettings v={v} set={set} ro={ro} />
      </div>
      )}
      {section === 'origin' && <OriginSettings v={v} set={set} ro={ro} />}
      {section === 'countries' && <CountryRule v={v} set={set} ro={ro} />}
      {section === 'user-agents' && <div className="mb-5"><UserAgentSwitch v={v} set={set} ro={ro} /></div>}
      {SEC_LIST[section as SecSection] && <SecurityListView view={SEC_LIST[section as SecSection]!} />}
      {section === 'networks' && <LineNetworks />}

      {section === 'domains' && <DomainsSettings />}
      {section === 'status-page' && <StatusPageSettings v={v} set={set} ro={ro} />}
      {section === 'reseller-groups' && <ResellerGroupsSettings />}
      {section === 'shop' && shopOK && <ShopSettingsLinks />}
      {section === 'logos' && (logosOK ? <LogoLibraryCard /> : <Alert tone="info">{t('admin.settings_logos_no_access')}</Alert>)}
      {section === 'transcoding' && (logosOK ? <TranscodeProfilesSection /> : <Alert tone="info">{t('admin.settings_logos_no_access')}</Alert>)}
      {section === 'data' && <DataSettings v={v} set={set} ro={ro} />}
      {section === 'integrations' && <IntegrationsSettings go={go} v={v} set={set} ro={ro} />}
      {section === 'mail' && (
        <div className="space-y-5">
          <section>
            <h2 className="mb-1 text-sm font-semibold text-text">{t('admin.mail_outgoing')}</h2>
            <p className="mb-3 text-[13px] text-muted">{t('admin.mail_outgoing_sub')}</p>
            <MailSettings />
          </section>
          <section>
            <h2 className="mb-1 text-sm font-semibold text-text">{t('admin.mtpl_title')}</h2>
            <p className="mb-3 text-[13px] text-muted">{t('admin.mtpl_sub')}</p>
            <MailTemplates />
          </section>
          <section>
            <h2 className="mb-1 text-sm font-semibold text-text">{t('admin.mail_incoming')}</h2>
            <p className="mb-3 text-[13px] text-muted">{t('admin.mail_incoming_sub')}</p>
            <CardGrid><TicketMailboxCard /></CardGrid>
          </section>
        </div>
      )}
      {section === 'notify' && <NotifySettings />}
      {section === 'stb' && <PortalSettings v={v} set={set} ro={ro} />}
      {section === 'streaming' && <StreamingSettings v={v} set={set} ro={ro} />}
      {section === 'system' && <SystemStatus go={go} />}
      {section === 'account' && (isOwner ? <AccountLinkSettings /> : <Alert tone="info">{t('admin.hql_owner_only')}</Alert>)}
      {section === 'changed' && <ChangedSettings v={v} defaults={settings.data.defaults} keys={settings.data.keys} setValues={setValues} ro={ro} go={go} sectionLabel={sectionLabel} />}
      {section === 'transfer' && <SettingsTransfer v={v} keys={settings.data.keys} version={info.version} setValues={setValues} ro={ro} />}
      </div>
      </SubNav>
      {canWrite && <FormBar autoHide dirty={dirtyKeys.length > 0} onDiscard={() => setEdits({})} saving={save.isPending} disabled={dirtyKeys.length === 0}
        saveLabel={dirtyKeys.length > 0 ? t(dirtyKeys.length === 1 ? 'admin.save_n_changes_one' : 'admin.save_n_changes', { n: dirtyKeys.length }) : t('admin.save')} />}
    </form>
  );
}
