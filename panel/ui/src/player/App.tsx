import { useEffect, useMemo, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { CalendarClock, CalendarDays, Clapperboard, Copy, Download, Film, Inbox, Keyboard, LogOut, Megaphone, MonitorOff, Radio, Users, X, UserRound } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { BrandMark } from '../components/BrandMark';
import { useBrand, useBrandTitle } from '../lib/brand';
import { Menu, cn } from '../components/ui';
import { useCopy } from '../components/useCopy';
import { XC, currentSession, pullResume, saveAccount, setSession, type Account, type UserInfo } from './api';
import { Login, Refused, panelSays, signIn } from './Login';
import { useAdultLock } from './adult';
import { LiveView } from './LiveView';
import { GuideView, type GuideIntent } from './GuideView';
import { VodView, type ReportTarget } from './VodView';
import { ReportDialog, RequestDialog } from './Dialogs';
import { ShortcutHelp } from './ShortcutHelp';
import { useShortcuts } from './shortcuts';
import { LanguageMenu } from '../components/LanguageMenu';

type View = 'live' | 'guide' | 'movie' | 'series';

export function PlayerApp() {
  useBrandTitle('Player', useBrand());
  const { t, lang } = useI18n();
  const [acc, setAcc] = useState<Account | null>(null);
  const [info, setInfo] = useState<UserInfo | null>(null);
  const [booting, setBooting] = useState(true);
  const [bootError, setBootError] = useState<{ key: string; text?: string } | null>(null);
  const qc = useQueryClient();

  // Restore the remembered session.
  useEffect(() => {
    const s = currentSession();
    if (!s) { setBooting(false); return; }
    signIn(s, lang).then((i) => { setAcc(s); setInfo(i); }, (e: unknown) => {
      // only the panel's own no ends the remembered session, not an outage
      if (e instanceof Refused) setSession(null, false);
      setBootError(e instanceof Refused ? { text: e.known ? e.message : '', key: 'ui.session_expired' } : { text: panelSays(e), key: 'error.panel_unreachable' }); // the texts may not be here yet
    }).finally(() => setBooting(false));
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const login = (a: Account, i: UserInfo, remember: boolean) => {
    setSession(a, remember);
    if (remember) saveAccount(a);
    qc.clear();
    setAcc(a);
    setInfo(i);
  };
  const logout = () => { setSession(null, false); qc.clear(); setAcc(null); setInfo(null); };

  if (booting) return <div className="flex h-full items-center justify-center bg-bg"><span className="size-8 animate-spin rounded-full border-2 border-border border-t-primary" /></div>;
  if (!acc || !info) return <Login onLogin={login} error={bootError ? bootError.text || t(bootError.key) : ''} />;
  return <Shell acc={acc} info={info} onLogout={logout} />;
}

function Shell({ acc, info, onLogout }: { acc: Account; info: UserInfo; onLogout: () => void }) {
  const { t, lang } = useI18n();
  const copy = useCopy();
  const xc = useMemo(() => new XC(acc), [acc]);
  const adult = useAdultLock(xc, info);
  const [view, setView] = useState<View>(() => (sessionStorage.getItem('iptvos.player.view') as View) || 'live');
  const [report, setReport] = useState<ReportTarget | null>(null);
  const [requests, setRequests] = useState(false);
  const [keys, setKeys] = useState(false);
  // in fullscreen only the picture is shown
  const showKeys = () => { if (document.fullscreenElement) document.exitFullscreen().catch(() => {}); setKeys(true); };
  useShortcuts({ '?': showKeys });
  const [intent, setIntent] = useState<GuideIntent | null>(null);
  const [synced, setSynced] = useState(false);
  // Continue watching from other devices before the VOD views read it.
  useEffect(() => { pullResume(xc).finally(() => setSynced(true)); }, [xc]);
  useEffect(() => { try { sessionStorage.setItem('iptvos.player.view', view); } catch { /* ignore */ } }, [view]);

  const exp = info.exp_date ? new Date(Number(info.exp_date) * 1000).toLocaleDateString(lang) : t('ui.never');
  // Banners: the operator's message (hidden until it changes) and the expiry notice.
  const bannerKey = 'iptvos.player.broadcast';
  const [seenBroadcast, setSeenBroadcast] = useState(() => { try { return localStorage.getItem(bannerKey) ?? ''; } catch { return ''; } });
  const broadcast = (info.broadcast ?? '').trim();
  const hideBroadcast = () => { setSeenBroadcast(broadcast); try { localStorage.setItem(bannerKey, broadcast); } catch { /* private mode */ } };
  const [hideExpiry, setHideExpiry] = useState(false);
  const [hideNoPlayer, setHideNoPlayer] = useState(false);
  const tabs: { id: View; label: string; icon: React.ReactNode }[] = [
    { id: 'live', label: t('ui.live'), icon: <Radio /> },
    { id: 'guide', label: t('ui.guide'), icon: <CalendarDays /> },
    { id: 'movie', label: t('ui.movies'), icon: <Film /> },
    { id: 'series', label: t('ui.series'), icon: <Clapperboard /> },
  ];

  return (
    <div className="flex h-full flex-col bg-bg">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-border bg-surface px-3">
        <BrandMark className="mr-2 hidden sm:inline-flex" />
        <nav className="flex gap-1">
          {tabs.map((tb) => (
            <button key={tb.id} type="button" onClick={() => setView(tb.id)} aria-label={tb.label}
              className={cn('flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm whitespace-nowrap [&_svg]:size-4', view === tb.id ? 'bg-primary-soft font-medium text-primary' : 'text-text-2 hover:bg-surface-2')}>
              {tb.icon}<span className="hidden sm:inline">{tb.label}</span>
            </button>
          ))}
        </nav>
        <span className="flex-1" />
        <button type="button" onClick={() => setRequests(true)} aria-label={t('ui.request_title')} className="flex items-center gap-1.5 rounded-md px-3 py-1.5 text-sm text-text-2 hover:bg-surface-2 [&_svg]:size-4">
          <Inbox /><span className="hidden whitespace-nowrap lg:inline">{t('ui.request_title')}</span>
        </button>
        <LanguageMenu compact="lg" />
        <Menu label={acc.username}
          trigger={(p) => (
            <button type="button" {...p} className="flex items-center gap-2 rounded-full p-0.5 pr-2 hover:bg-surface-3">
              <span className="flex size-8 items-center justify-center rounded-full bg-primary-soft text-sm font-semibold text-primary uppercase">{acc.username.slice(0, 2)}</span>
              <span className="hidden max-w-32 truncate text-sm font-medium whitespace-nowrap text-text lg:inline">{acc.username}</span>
            </button>
          )}
          items={[
            { label: <span className="block text-xs text-muted">{t('ui.expires')}: <b className="text-text">{exp}</b><br />{t('ui.connections')}: <b className="text-text">{info.active_cons} / {info.max_connections === '0' ? '∞' : info.max_connections}</b></span>, onSelect: () => {} },
            'separator',
            { label: t('ui.copy_m3u'), icon: <Copy />, onSelect: () => copy(xc.m3uURL(info.playlist_url_style)) },
            { label: t('ui.download_m3u'), icon: <Download />, onSelect: () => { location.href = xc.m3uURL(info.playlist_url_style); } },
            'separator',
            { label: t('ui.shortcuts'), icon: <Keyboard />, onSelect: showKeys },
            { label: t('ui.my_account'), icon: <UserRound />, onSelect: () => { location.href = '/account'; } },
            { label: t('ui.switch_account'), icon: <Users />, onSelect: onLogout },
            { label: t('ui.logout'), icon: <LogOut />, onSelect: onLogout },
          ]}
        />
      </header>
      {broadcast && broadcast !== seenBroadcast && (
        <Banner icon={<Megaphone />} onClose={hideBroadcast} closeLabel={t('admin.close')}>{broadcast}</Banner>
      )}
      {info.web_player === false && !hideNoPlayer && (
        <Banner tone="warning" icon={<MonitorOff />} onClose={() => setHideNoPlayer(true)} closeLabel={t('admin.close')}>{t('ui.web_player_off')}</Banner>
      )}
      {info.expiry_warning && !hideExpiry && (
        <Banner tone="warning" icon={<CalendarClock />} onClose={() => setHideExpiry(true)} closeLabel={t('admin.close')}>{t('ui.expiry_banner', { date: exp })}</Banner>
      )}
      <main className="flex min-h-0 flex-1 flex-col">
        {view === 'live' && <LiveView key={acc.username} xc={xc} onReport={setReport} adult={adult} intent={intent} onIntent={() => setIntent(null)} />}
        {view === 'guide' && <GuideView xc={xc} adult={adult} onOpen={(i) => { setIntent(i); setView('live'); }} />}
        {view === 'movie' && <VodView key={synced ? 'movie' : 'movie-local'} xc={xc} adult={adult} kind="movie" perWork={info.vod_listing === 'work'} onReport={setReport} onRequest={() => setRequests(true)} />}
        {view === 'series' && <VodView key={synced ? 'series' : 'series-local'} xc={xc} adult={adult} kind="series" perWork={info.vod_listing === 'work'} onReport={setReport} onRequest={() => setRequests(true)} />}
      </main>
      {report && <ReportDialog xc={xc} target={report} onClose={() => setReport(null)} />}
      {keys && <ShortcutHelp onClose={() => setKeys(false)} />}
      {requests && <RequestDialog xc={xc} onClose={() => setRequests(false)} />}
    </div>
  );
}

function Banner({ icon, children, onClose, closeLabel, tone = 'info' }: { icon: React.ReactNode; children: React.ReactNode; onClose: () => void; closeLabel: string; tone?: 'info' | 'warning' }) {
  return (
    <div role="status" className={cn('flex items-start gap-2.5 border-b px-4 py-2 text-[13px] [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0',
      tone === 'warning' ? 'border-warning/30 bg-warning-soft text-text' : 'border-primary/20 bg-primary-soft text-text')}>
      {icon}
      <span className="min-w-0 flex-1 whitespace-pre-line">{children}</span>
      <button type="button" onClick={onClose} aria-label={closeLabel} title={closeLabel} className="rounded p-0.5 text-muted hover:text-text"><X className="size-4" /></button>
    </div>
  );
}
