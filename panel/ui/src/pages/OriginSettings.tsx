import { useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, Cloud, EyeOff, Info, Link2, ListChecks, Lock, Search, ShieldCheck } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import type { SettingsValues } from '../lib/types';
import { useSaveSettings } from '../lib/queries';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, InfoTip, NumberInput, Switch, TipPart, useToast, type Tone } from '../components/ui';
import { CloudflareResult, useCloudflareCheck } from './CloudflareCheck';

interface Step { key: string; state: 'done' | 'todo' | 'problem' | 'optional' }
interface OriginState {
  cf_ranges: number; cf_updated: string | null; via_cloudflare: boolean; your_ip: string;
  state: { mode: boolean; notice: '' | 'mode_off' | 'mode_unused'; seen_cloudflare: number; seen_direct: number; proxied: string[] | null; servers_proxied: string[] | null; steps: Step[]; checked_at: string | null; leaks_at: string | null };
}
const stepTone: Record<Step['state'], Tone> = { done: 'success', todo: 'neutral', problem: 'danger', optional: 'neutral' };
interface Finding { key: string; level: 'ok' | 'warn' | 'info'; args?: Record<string, string> }

type Set = <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void;

/** One feature: title with its info tip, a status badge and the controls. */
function Feature({ icon, title, tip, status, children }: { icon: ReactNode; title: string; tip: ReactNode; status?: ReactNode; children: ReactNode }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={icon} title={<span className="flex flex-wrap items-center gap-2">{title}<InfoTip label={t('admin.or_info')} title={title}>{tip}</InfoTip>{status}</span>} />
      <CardBody className="space-y-4">{children}</CardBody>
    </Card>
  );
}

function Tip({ does, brings, rec }: { does: string; brings: string; rec: string }) {
  const { t } = useI18n();
  return (<><TipPart label={t('admin.or_tip_does')}>{does}</TipPart><TipPart label={t('admin.or_tip_brings')}>{brings}</TipPart><TipPart label={t('admin.or_tip_rec')}>{rec}</TipPart></>);
}

/** Settings › Security › Origin protection: hide the main server, keep the streams safe. */
export function OriginSettings({ v, set, ro }: { v: SettingsValues; set: Set; ro: boolean }) {
  const { t, lang } = useI18n();
  const q = useQuery({ queryKey: ['origin'], queryFn: () => api<OriginState>('GET', '/api/admin/origin'), refetchInterval: 30000 });
  const s = q.data;
  const toast = useToast();
  const qc = useQueryClient();
  const save = useSaveSettings();
  // The one click of a notice: it saves this switch alone, whatever else is being edited.
  const setMode = useMutation({
    mutationFn: (on: boolean) => save.mutateAsync({ cf_mode: on }),
    onSuccess: () => { toast(t('admin.saved')); qc.invalidateQueries({ queryKey: ['origin'] }); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const cf = useCloudflareCheck();
  const [leaks, setLeaks] = useState<{ findings: Finding[]; main_ips: string[] } | null>(null);
  const check = useMutation({
    mutationFn: () => api<{ findings: Finding[]; main_ips: string[] }>('GET', '/api/admin/origin/leaks'),
    onSuccess: (d) => { setLeaks(d); qc.invalidateQueries({ queryKey: ['origin'] }); },
    onError: (e) => toast((e as Error).message, 'error'),
  });

  const legacy = v.playlist_links === 'legacy'; // links with the password in them open anywhere
  const bound = v.bind_token_ip && !legacy;
  const notice = s?.state.notice;

  return (
    <div className="space-y-5">
      <Alert tone="info" title={t('admin.or_intro_title')}>{t('admin.or_intro')}</Alert>
      {notice === 'mode_off' && (
        <Alert tone="warning" title={t('admin.or_notice_off_title')}
          action={!ro && <Button size="sm" loading={setMode.isPending} onClick={() => setMode.mutate(true)}>{t('admin.or_notice_switch')}</Button>}>
          {t('admin.or_notice_off')}
        </Alert>
      )}
      {notice === 'mode_unused' && (
        <Alert tone="info" title={t('admin.or_notice_unused_title')}
          action={!ro && <Button size="sm" loading={setMode.isPending} onClick={() => setMode.mutate(false)}>{t('admin.or_notice_switch_off')}</Button>}>
          {t('admin.or_notice_unused', { n: s!.state.seen_direct })}
        </Alert>
      )}

      {/* the way behind Cloudflare: each step shows by itself whether it is done */}
      {s && (
        <Card>
          <CardHeader icon={<ListChecks />} title={t('admin.or_steps_title')} description={t('admin.or_steps_sub')} />
          <CardBody>
            <ol className="grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4">
              {s.state.steps.map((st, i) => (
                <li key={st.key} className="flex min-h-24 flex-col gap-1 rounded-lg border border-border bg-surface-2 p-3">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-xs text-muted">{t('admin.or_step_n', { n: i + 1 })}</span>
                    <Badge tone={stepTone[st.state]} dot={st.state !== 'optional'}>{t(`admin.or_st_${st.state}`)}</Badge>
                  </div>
                  <p className="text-sm font-medium text-text">{t(`admin.or_step_${st.key}`)}</p>
                  <p className="text-xs text-text-2">{t(`admin.or_step_${st.key}_hint`)}</p>
                </li>
              ))}
            </ol>
          </CardBody>
        </Card>
      )}

      {/* 1 · Cloudflare */}
      <Feature icon={<Cloud />} title={t('admin.or_cf_title')}
        tip={<Tip does={t('admin.or_cf_does')} brings={t('admin.or_cf_brings')} rec={t('admin.or_cf_rec')} />}
        status={s && <Badge tone={s.via_cloudflare ? 'success' : 'neutral'} dot>{t(s.via_cloudflare ? 'admin.or_cf_via' : 'admin.or_cf_direct')}</Badge>}>
        <Switch checked={v.cf_mode} onChange={set('cf_mode')} disabled={ro} label={t('admin.or_cf_switch')} description={t('admin.or_cf_switch_desc')} />
        {s && (
          <p className="text-[13px] text-muted">
            {t('admin.or_cf_state', { ip: s.your_ip, n: s.cf_ranges })} {s.cf_updated ? t('admin.or_cf_updated', { when: fmtRelative(s.cf_updated, lang) }) : t('admin.or_cf_builtin')}
          </p>
        )}
      </Feature>

      {/* 2 · the Cloudflare check */}
      <Feature icon={<ShieldCheck />} title={t('admin.cfc_title')}
        tip={<Tip does={t('admin.cfc_does')} brings={t('admin.cfc_brings')} rec={t('admin.cfc_rec')} />}>
        <div className="flex flex-wrap items-center gap-3">
          <Button icon={<Search />} loading={cf.isPending} disabled={ro} onClick={() => cf.mutate(0)}>{t('admin.cfc_run')}</Button>
          {s?.state.checked_at && <span className="text-[13px] text-muted">{fmtRelative(s.state.checked_at, lang)}</span>}
        </div>
        {cf.data && <CloudflareResult result={cf.data} onChanged={() => cf.mutate(0)} />}
      </Feature>

      {/* 3 · links bound to the IP */}
      <Feature icon={<Link2 />} title={t('admin.or_tok_title')}
        tip={<Tip does={t('admin.or_tok_does')} brings={t('admin.or_tok_brings')} rec={t('admin.or_tok_rec')} />}
        status={<Badge tone={bound ? 'success' : 'neutral'} dot>{t(bound ? 'admin.on' : 'admin.off')}</Badge>}>
        <Switch checked={v.bind_token_ip} onChange={set('bind_token_ip')} disabled={ro} label={t('admin.set_bind_ip')} description={t('admin.set_bind_ip_desc')} />
        {v.bind_token_ip && legacy && <Alert tone="warning">{t('admin.or_tok_legacy')}</Alert>}
        <Field label={t('admin.set_token_ttl')} hint={t('admin.or_tok_ttl_hint')}>
          {(id) => <NumberInput id={id} min={1} max={720} fallback={1} value={v.token_ttl_hours} disabled={ro} className="tabular w-28!"
            onChange={(n) => set('token_ttl_hours')(n)} />}
        </Field>
      </Feature>

      {/* 4 · leak check */}
      <Feature icon={<EyeOff />} title={t('admin.or_leak_title')}
        tip={<Tip does={t('admin.or_leak_does')} brings={t('admin.or_leak_brings')} rec={t('admin.or_leak_rec')} />}>
        <div className="flex flex-wrap items-center gap-3">
          <Button icon={<Search />} loading={check.isPending} onClick={() => check.mutate()}>{t('admin.or_leak_run')}</Button>
          {leaks && <span className="text-[13px] text-muted">{leaks.main_ips.length ? t('admin.or_leak_main', { ips: leaks.main_ips.join(', ') }) : ''}</span>}
        </div>
        {leaks && (
          <ul className="divide-y divide-border rounded-lg border border-border">
            {leaks.findings.length === 0 && <li className="flex items-center gap-2 px-3 py-2.5 text-sm text-success"><CheckCircle2 className="size-4" />{t('admin.or_leak_none')}</li>}
            {leaks.findings.map((f, i) => (
              <li key={i} className="flex items-start gap-2.5 px-3 py-2.5 text-sm">
                {f.level === 'ok' ? <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" /> : f.level === 'warn' ? <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" /> : <Info className="mt-0.5 size-4 shrink-0 text-info" />}
                <span className="text-text-2">{t(`admin.or_leak_${f.key}`, f.args ? { ...f.args, what: f.args.what ? t(`admin.or_what_${f.args.what}`) : '' } : undefined)}</span>
              </li>
            ))}
          </ul>
        )}
      </Feature>
      {ro && <p className="flex items-center gap-1.5 text-[13px] text-muted"><Lock className="size-4" />{t('admin.or_read_only')}</p>}
    </div>
  );
}
