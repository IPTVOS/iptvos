import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { CircleAlert, CircleCheck, LoaderCircle, Rocket, TriangleAlert, WandSparkles, Wrench } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Badge, Button, Modal, Skeleton, buttonClass, useConfirmAction, useToast, useToastError } from '../../components/ui';
import { sfApi, type FixAction, type Health, type HealthItem, type SFDistinct, type SFReason } from './api';
import type { EditorApi, TabKey } from './shared';

// The findings of the health check with their one-click fixes – in the
// Health tab and in "Ready to publish?", the screen the Publish button opens:
// every check runs at once, the findings are grouped by page, each with its
// fixes and a link to where it is, "Fix all safe items" applies the
// deterministic ones, and Publish is open once nothing red is left.

/** The checks of the list that are not the content checks: where they are fixed. */
const checkTab: Record<string, TabKey | undefined> = {
  domain: 'domains', tls: 'domains', payment: 'offer', plans: 'offer', prices: 'offer', legal: 'legal', seo: 'seo', distinct: 'pages', content: 'posts',
};

/** Where a finding is fixed by hand. */
export function findingTab(it: HealthItem): TabKey | undefined {
  if (checkTab[it.code]) return checkTab[it.code];
  const f = it.field ?? '';
  if (f.startsWith('legal.') || it.code === 'contact_email') return 'legal';
  if (f === 'announcement') return 'options';
  if (['logo', 'logo_dark', 'favicon', 'og_image'].includes(f)) return 'brand';
  if (it.code === 'seo_length' && it.page === undefined) return 'seo';
  if (it.page !== undefined || it.section) return 'pages';
  return undefined;
}

/** The findings a rewrite from the copy bank can fix: the ones about words. */
export const REWRITABLE = ['sample_text', 'text_overlap', 'same_title'];

/** The name of a page of the storefront, or its address when it is not there. */
export function usePageName(ed: EditorApi) {
  const { t } = useI18n();
  return (path: string | undefined) => {
    const p = ed.pages.find((x) => x.path === (path ?? ''));
    return p ? p.title?.[ed.sf.default_lang] || t(`admin.sf_kind_${p.kind}`) : `/${path ?? ''}`;
  };
}

/** A section as the person knows it: its type and its place on the page ("Questions and answers (3rd)" reads as "#3"); its id when it is gone. */
export function sectionName(ed: EditorApi, page: string | undefined, id: string, t: (k: string, v?: Record<string, string | number>) => string): string {
  const p = ed.pages.find((x) => (page === undefined ? x.sections.some((s) => s.id === id) : x.path === page));
  const i = p?.sections.findIndex((s) => s.id === id) ?? -1;
  return p && i >= 0 ? t('admin.sf_sec_at', { name: t(`admin.sf_sec_${p.sections[i].type}`), n: i + 1 }) : id;
}

/** One finding: its state, what it is about, its fixes and the way to it. */
export function FindingRow({ it, ed, onGo, busy, onBusy }: { it: HealthItem; ed: EditorApi; onGo?: () => void; busy: boolean; onBusy: (b: boolean) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const toastError = useToastError();
  const run = useConfirmAction();
  const pageName = usePageName(ed);
  const key = `admin.sf_health_${it.code}`, name = t(key);
  const to = findingTab(it);
  const icon = it.level === 'ok' ? <CircleCheck className="size-5 text-success" /> : it.level === 'warn' ? <TriangleAlert className="size-5 text-warning" /> : <CircleAlert className="size-5 text-danger" />;
  const fix = async (action: FixAction) => {
    if (action === 'keep_text') {
      await run({ title: t('admin.sf_keep_title'), description: t('admin.sf_keep_desc'), confirmLabel: t('admin.sf_fixa_keep_text'), success: t('admin.sf_ready_fixed'), action: () => ed.fix(it, action) });
      return;
    }
    onBusy(true);
    try { await ed.fix(it, action); toast(t('admin.sf_ready_fixed')); } catch (e) { toastError(e); onBusy(false); }
  };
  const where = [it.page !== undefined ? pageName(it.page) : '', it.section ? sectionName(ed, it.page, it.section, t) : '', it.lang ? it.lang.toUpperCase().replaceAll(',', ', ') : ''].filter(Boolean).join(' · ');
  return (
    <li className="flex flex-wrap items-center gap-x-3 gap-y-2 px-5 py-3">
      {icon}
      <div className="min-w-48 flex-1">
        <p className="text-sm font-medium text-text">{name === key ? it.code : name} <span className="sr-only">– {t(`admin.sf_level_${it.level}`)}</span></p>
        {(it.detail || where) && <p className="text-[13px] text-text-2">{it.detail}{it.detail && where ? ' · ' : ''}{where && <span className="text-muted">{where}</span>}</p>}
      </div>
      {it.level !== 'ok' && (
        <div className="flex flex-wrap items-center gap-2">
          {!ed.ro && (it.fixes ?? []).map((a) => (
            <Button key={a} size="sm" variant={a === it.safe ? 'primary' : 'secondary'} icon={<Wrench />} disabled={busy} onClick={() => fix(a)}
              title={a === 'fill_lang' ? t('admin.sf_fixa_fill_lang_hint') : undefined}>{t(`admin.sf_fixa_${a}`)}</Button>
          ))}
          {to && <Button size="sm" variant="ghost" onClick={() => { onGo?.(); ed.jump({ tab: to, page: it.page, section: it.section, field: it.field, lang: it.lang }); }}>{t('admin.sf_fix_in', { tab: t(`admin.sf_tab_${to}`) })}</Button>}
          {it.code === 'credits' && !ed.staff && <Link to="/billing" className={buttonClass({ size: 'sm' })}>{t('admin.buy_credits')}</Link>}
          {it.code === 'mail' && ed.staff && <Link to="/settings" className={buttonClass({ size: 'sm' })}>{t('admin.nav_settings')}</Link>}
        </div>
      )}
    </li>
  );
}

export type ReadyMode = 'closed' | 'check' | 'open';

/**
 * "Ready to publish?": health, the distinctness check, the missing
 * languages and images, all at once. Red stops publishing; warnings may stay.
 * It stays open while the editor reloads after a fix (the mode lives above
 * the editor): 'check' runs the checks first, 'open' shows the last result.
 */
export function ReadyDialog({ ed, mode, setMode, health, refetchHealth, distinct, setDistinct, publishing, onPublish }: {
  ed: EditorApi; mode: ReadyMode; setMode: (m: ReadyMode) => void;
  health: Health | undefined; refetchHealth: () => Promise<unknown>;
  distinct: SFDistinct; setDistinct: (d: SFDistinct) => void;
  publishing: boolean; onPublish: () => Promise<boolean>;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const toastError = useToastError();
  const run = useConfirmAction();
  const pageName = usePageName(ed);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);
  const started = useRef(false);
  const close = useRef(() => setMode('closed')).current;

  useEffect(() => {
    if (mode !== 'check' || started.current) return;
    started.current = true;
    (async () => {
      try {
        await ed.flush();
        const d = await sfApi.distinct(ed.sf.id);
        setDistinct({ ...d, reasons: d.reasons ?? [] });
        await refetchHealth();
        setMode('open');
      } catch (e) { setFailed(e instanceof Error ? e.message : String(e)); setMode('open'); }
    })();
  }, [mode]); // eslint-disable-line react-hooks/exhaustive-deps

  const checking = mode === 'check' || !health;
  // the distinctness summary is shown as its findings; sample text is a content finding of its own
  const items = (health?.items ?? []).filter((i) => i.level !== 'ok' && i.code !== 'distinct');
  const reasons = distinct.reasons.filter((r) => r.code !== 'sample_text');
  const passed = (health?.items ?? []).filter((i) => i.level === 'ok').length;
  const blocking = items.filter((i) => i.level === 'error').length + reasons.filter((r) => r.block).length;
  const warnings = items.length + reasons.length - blocking;
  const safe = items.filter((i) => i.safe).length;

  // grouped by page: the whole storefront first, then the pages in the editor's order
  const order = ['\u0000', ...ed.pages.map((p) => p.path)];
  const groups = new Map<string, { items: HealthItem[]; reasons: SFReason[] }>();
  const group = (page: string | undefined) => {
    const k = page === undefined ? '\u0000' : page;
    if (!groups.has(k)) groups.set(k, { items: [], reasons: [] });
    return groups.get(k)!;
  };
  for (const it of items) group(it.page).items.push(it);
  // a finding of the whole site has no page (nor has one of the home page: it is told by its detail)
  for (const r of reasons) group(!r.page && !r.section && (r.detail?.startsWith('site ') || ['same_look', 'same_identity'].includes(r.code)) ? undefined : r.page ?? '').reasons.push(r);
  const keys = [...groups.keys()].sort((a, b) => (order.indexOf(a) + 1 || 999) - (order.indexOf(b) + 1 || 999));

  const fixAll = async () => {
    setBusy(true);
    try { const n = await ed.fixAll(); toast(t('admin.sf_ready_fix_all_done', { n })); } catch (e) { toastError(e); setBusy(false); }
  };
  const reasonText = (r: SFReason) => {
    const key = `admin.sf_reason_${r.code}`;
    const s = t(key, { other: r.other || t('admin.sf_reason_another'), page: pageName(r.page) });
    return s === key ? r.detail || r.code : s;
  };
  const rewrite = (r: SFReason) => run({ title: t('admin.sf_rewrite_title'), description: t('admin.sf_ready_rewrite_desc'), confirmLabel: t('admin.sf_rewrite_action'), success: t('admin.sf_rewrite_done'), action: () => ed.rewrite(r) });
  const publish = async () => { if (await onPublish()) close(); };

  return (
    <Modal open={mode !== 'closed'} onClose={close} width={760} title={t('admin.sf_ready_title')} description={t('admin.sf_ready_desc')}
      footer={(
        <>
          {!ed.ro && safe > 0 && !checking && <Button icon={<WandSparkles />} disabled={busy} onClick={fixAll} className="mr-auto">{t('admin.sf_ready_fix_all', { n: safe })}</Button>}
          <Button onClick={close}>{t('admin.cancel')}</Button>
          {!ed.ro && <Button variant="primary" icon={<Rocket />} loading={publishing} disabled={checking || busy || blocking > 0} onClick={publish}
            title={blocking > 0 ? t('admin.sf_ready_blocked_hint') : undefined}>{t('admin.sf_publish')}</Button>}
        </>
      )}>
      {failed && <Alert tone="danger">{failed}</Alert>}
      {checking ? (
        <div className="space-y-3" role="status" aria-live="polite">
          <p className="flex items-center gap-2 text-sm text-text-2"><LoaderCircle className="size-4 animate-spin" />{t('admin.sf_ready_checking')}</p>
          <Skeleton className="h-16" /><Skeleton className="h-16" /><Skeleton className="h-16" />
        </div>
      ) : (
        <>
          <div className="flex flex-wrap items-center gap-2" role="status" aria-live="polite">
            {blocking > 0 ? <Badge tone="danger">{t('admin.sf_ready_blocking', { n: blocking })}</Badge> : <Badge tone="success">{t('admin.sf_ready_no_blocking')}</Badge>}
            {warnings > 0 && <Badge tone="warning">{t('admin.sf_ready_warnings', { n: warnings })}</Badge>}
            <span className="text-[13px] text-muted">{t('admin.sf_ready_passed', { n: passed })}</span>
          </div>
          {blocking > 0 && <p className="text-[13px] text-text-2">{t('admin.sf_ready_blocked_hint')}</p>}
          {items.length + reasons.length === 0 && <p className="flex items-center gap-2 text-sm text-text-2"><CircleCheck className="size-4 text-success" />{t('admin.sf_ready_clean')}</p>}
          {keys.map((k) => {
            const g = groups.get(k)!;
            return (
              <section key={k} className="overflow-hidden rounded-lg border border-border">
                <h3 className="border-b border-border bg-surface-2 px-5 py-2 text-[13px] font-semibold text-text">{k === '\u0000' ? t('admin.sf_ready_site') : pageName(k)}</h3>
                <ul className="divide-y divide-border">
                  {g.items.map((it, i) => <FindingRow key={i} it={it} ed={ed} busy={busy} onBusy={setBusy} onGo={close} />)}
                  {g.reasons.map((r, i) => (
                    <li key={`r${i}`} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-5 py-3">
                      {r.block ? <CircleAlert className="size-5 text-danger" /> : <TriangleAlert className="size-5 text-warning" />}
                      <div className="min-w-48 flex-1">
                        <p className="text-sm font-medium text-text">{t('admin.sf_health_distinct')} <span className="sr-only">– {t(r.block ? 'admin.sf_level_error' : 'admin.sf_level_warn')}</span></p>
                        <p className="text-[13px] text-text-2">{reasonText(r)}</p>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        {!ed.ro && REWRITABLE.includes(r.code) && <Button size="sm" icon={<WandSparkles />} disabled={busy} onClick={() => rewrite(r)}>{t('admin.sf_rewrite_action')}</Button>}
                        <Button size="sm" variant="ghost" onClick={() => { close(); ed.jump({ tab: r.code === 'same_look' || r.code === 'same_identity' ? 'brand' : 'pages', page: r.page, section: r.section }); }}>{t('admin.sf_distinct_go')}</Button>
                      </div>
                    </li>
                  ))}
                </ul>
              </section>
            );
          })}
        </>
      )}
    </Modal>
  );
}
