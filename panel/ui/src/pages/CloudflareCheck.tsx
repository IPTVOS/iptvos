import { useMutation, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, CheckCircle2, CircleAlert, Info, Wrench } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useSaveSettings } from '../lib/queries';
import { Alert, Button, Modal, Skeleton, useConfirm, useToast } from '../components/ui';

export interface CfFix { id: string; zone: string; setting: string; from: string; to: string }
export interface CfFinding { key: string; level: 'bad' | 'warn' | 'info' | 'ok'; args?: Record<string, string>; fix?: CfFix }
export interface CfChecked { host: string; proxied: boolean; limited?: boolean; findings: CfFinding[] }
export interface CfResult { domains: CfChecked[]; general: CfFinding[]; mode: boolean; token: boolean }

/** Runs the Cloudflare check of one domain (its id) or of every name of the panel (0). */
export function useCloudflareCheck() {
  const toast = useToast();
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (domainId: number) => api<CfResult>('POST', '/api/admin/origin/cloudflare', { domain_id: domainId }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['origin'] }),
    onError: (e) => toast((e as Error).message, 'error'),
  });
}

/**
 * The Cloudflare mode, switched with one click from a notice or a finding: the dialog says
 * first what changes, then this switch alone is saved, whatever else is being edited.
 */
export function useModeSwitch(onDone?: () => void) {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const qc = useQueryClient();
  const save = useSaveSettings();
  const m = useMutation({
    mutationFn: (on: boolean) => save.mutateAsync({ cf_mode: on }),
    onSuccess: () => { toast(t('admin.saved')); qc.invalidateQueries({ queryKey: ['origin'] }); onDone?.(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const ask = async (on: boolean) => {
    const ok = await confirm({
      title: t(on ? 'admin.or_switch_on_title' : 'admin.or_switch_off_title'),
      description: t(on ? 'admin.or_switch_on_text' : 'admin.or_switch_off_text'),
      confirmLabel: t(on ? 'admin.or_notice_switch' : 'admin.or_notice_switch_off'), cancelLabel: t('admin.cancel'),
    });
    if (ok) m.mutate(on);
  };
  return { ask, pending: m.isPending };
}

// What a change at Cloudflare means for the whole zone, by fix (each key is named here so the
// check of the texts sees it).
const fixText: Record<string, string> = {
  ssl_strict: 'admin.cfc_fix_ssl_strict', ssl_full: 'admin.cfc_fix_ssl_full', https_off: 'admin.cfc_fix_https_off',
  rocket_off: 'admin.cfc_fix_rocket_off', security_norm: 'admin.cfc_fix_security_norm', bots_off: 'admin.cfc_fix_bots_off',
};
// What this server's certificate for the name allows (the encryption mode's finding).
const certText: Record<string, string> = { valid: 'admin.cfc_cert_valid', invalid: 'admin.cfc_cert_invalid', none: 'admin.cfc_cert_none' };

const icons = {
  bad: <CircleAlert className="mt-0.5 size-4 shrink-0 text-danger" />,
  warn: <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning" />,
  info: <Info className="mt-0.5 size-4 shrink-0 text-info" />,
  ok: <CheckCircle2 className="mt-0.5 size-4 shrink-0 text-success" />,
};

/**
 * The findings of a check: for a fault what is wrong, what it does to customers and where to
 * change it at Cloudflare; the owner can let the panel make the change the API token allows.
 */
export function CloudflareFindings({ host, findings, onChanged }: { host?: string; findings: CfFinding[]; onChanged: () => void }) {
  const { t } = useI18n();
  const { isOwner, canWrite } = useAuth();
  const toast = useToast();
  const confirm = useConfirm();
  const mode = useModeSwitch(onChanged);
  const fix = useMutation({
    mutationFn: (f: CfFix) => api<CfFix>('POST', '/api/admin/origin/cloudflare/fix', { host, fix: f.id }),
    onSuccess: (f) => { toast(t('admin.cfc_fixed', { zone: f.zone, setting: f.setting, to: f.to })); onChanged(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const ask = async (f: CfFix) => {
    if (f.id === 'mode') { void mode.ask(true); return; } // the panel's own switch: nothing changes at Cloudflare
    const what = t(fixText[f.id] ?? 'admin.cfc_fix_other', { zone: f.zone, host: host ?? '', setting: f.setting, from: f.from || '–', to: f.to });
    if (await confirm({ title: t('admin.cfc_fix_title', { zone: f.zone }), description: `${what} ${t('admin.cfc_fix_text')}`, confirmLabel: t('admin.cfc_fix_confirm'), cancelLabel: t('admin.cancel') })) fix.mutate(f);
  };
  const args = (f: CfFinding) => ({
    ...f.args,
    ...(f.args?.what ? { what: t(`admin.cfc_what_${f.args.what}`) } : {}),
    ...(f.args?.how ? { how: t(`admin.cfc_how_${f.args.how}`) } : {}),
  });
  return (
    <ul className="divide-y divide-border rounded-lg border border-border">
      {findings.map((f, i) => {
        const fault = f.level === 'bad' || f.level === 'warn';
        return (
          <li key={i} className="flex flex-col gap-2 px-3 py-2.5 text-sm sm:flex-row sm:items-start">
            <div className="flex min-w-0 flex-1 items-start gap-2.5">
            {icons[f.level]}
            <div className="min-w-0 flex-1 space-y-1">
              <p className={fault ? 'font-medium break-words text-text' : 'break-words text-text-2'}>{t(`admin.cfc_f_${f.key}`, args(f))}</p>
              {fault && (
                <>
                  <p className="text-[13px] break-words text-text-2"><span className="font-medium text-text">{t('admin.cfc_effect')}:</span> {t(`admin.cfc_e_${f.key}`, args(f))}</p>
                  <p className="text-[13px] break-words text-text-2"><span className="font-medium text-text">{t('admin.cfc_where')}:</span> {t(`admin.cfc_w_${f.key}`, args(f))}</p>
                  {f.args?.cert && certText[f.args.cert] && <p className="text-[13px] break-words text-text-2"><span className="font-medium text-text">{t('admin.cfc_cert')}:</span> {t(certText[f.args.cert], { host: host ?? '' })}</p>}
                </>
              )}
            </div>
            </div>
            {f.fix && ((f.fix.id === 'mode' ? canWrite : isOwner)
              ? <Button size="sm" className="ml-6.5 self-start sm:ml-0" icon={<Wrench />} loading={fix.isPending || (f.fix.id === 'mode' && mode.pending)} onClick={() => ask(f.fix!)}>{t(f.fix.id === 'mode' ? 'admin.or_notice_switch' : 'admin.cfc_fix')}</Button>
              : f.fix.id !== 'mode' && <span className="ml-6.5 text-xs text-muted sm:ml-0 sm:max-w-40">{t('admin.cfc_owner')}</span>)}
          </li>
        );
      })}
    </ul>
  );
}

/** The whole result: what holds for all domains, then each name that runs through Cloudflare. */
export function CloudflareResult({ result, onChanged }: { result: CfResult; onChanged: () => void }) {
  const { t } = useI18n();
  const proxied = result.domains.filter((d) => d.proxied);
  if (proxied.length === 0 && result.general.length === 0) {
    return result.domains.length === 1
      ? (
        <div className="space-y-2">
          {result.domains[0].limited && <p className="text-[13px] text-text-2">{t('admin.cfc_limited')}</p>}
          <CloudflareFindings findings={result.domains[0].findings} onChanged={onChanged} />
        </div>
      )
      : <Alert tone="info">{t('admin.cfc_none')}</Alert>;
  }
  return (
    <div className="space-y-4">
      {result.general.length > 0 && (
        <div className="space-y-2">
          <p className="text-sm font-medium text-text">{t('admin.cfc_general')}</p>
          <CloudflareFindings findings={result.general} onChanged={onChanged} />
        </div>
      )}
      {proxied.map((d) => (
        <div key={d.host} className="space-y-2">
          <code className="block text-[13px] font-medium break-all text-text">{d.host}</code>
          {d.limited && <p className="text-[13px] text-text-2">{t('admin.cfc_limited')}</p>}
          <CloudflareFindings host={d.host} findings={d.findings} onChanged={onChanged} />
        </div>
      ))}
    </div>
  );
}

/** Settings › Domains › Check Cloudflare: the check of one domain. */
export function CloudflareCheckModal({ domain, result, loading, onAgain, onClose }: {
  domain: { id: number; host: string }; result?: CfResult; loading: boolean; onAgain: () => void; onClose: () => void;
}) {
  const { t } = useI18n();
  return (
    <Modal open onClose={onClose} width={720} title={t('admin.cfc_modal', { host: domain.host })}
      footer={<><Button onClick={onClose}>{t('admin.close')}</Button><Button variant="primary" loading={loading} onClick={onAgain}>{t('admin.cfc_again')}</Button></>}>
      {!result ? <Skeleton className="h-40" /> : <CloudflareResult result={result} onChanged={onAgain} />}
    </Modal>
  );
}
