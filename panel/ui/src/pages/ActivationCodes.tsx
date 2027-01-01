import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { ClipboardCopy, Download, Ticket } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { csvText, saveCsv } from '../lib/csv';
import { fmtDate } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { fromFirstUse } from '../lib/lineStart';
import { useAccounts, useMyPlan, usePackages } from '../lib/queries';
import { isResellerRole } from '../lib/types';
import { packageLabel } from './LinePrice';
import { Alert, Button, CopyField, Field, Input, Modal, NumberInput, Select, useToast } from '../components/ui';

interface Made { codes: { id: number; username: string; password: string }[]; server: string; days: number; use_by: string }

const MAX_CODES = 200; // as the server's

/** Make activation codes: lines with a login each, whose time starts when they are first played. */
export function ActivationCodes({ onClose }: { onClose: () => void }) {
  const { t, lang } = useI18n();
  const { isStaff, admin } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const packages = usePackages();
  const accounts = useAccounts(isStaff);
  const unlimited = useMyPlan(!isStaff).data?.plan?.status === 'active' && !isStaff;
  const choices = (packages.data ?? []).filter((p) => p.enabled && !p.is_trial);
  const owners = (accounts.data ?? []).filter((a) => isResellerRole(a.role));
  const [pkg, setPkg] = useState<number | null>(null);
  const [count, setCount] = useState(10);
  const [prefix, setPrefix] = useState('');
  const [valid, setValid] = useState(365);
  const [notes, setNotes] = useState('');
  const [owner, setOwner] = useState(0);
  const chosen = choices.find((p) => p.id === pkg) ?? choices[0];
  const cost = isStaff || unlimited || !chosen ? 0 : Number((chosen.credits * count).toFixed(1));
  const balance = admin?.credits ?? 0;
  const short = cost > balance;
  const prefixOk = /^([a-zA-Z0-9][a-zA-Z0-9-]{0,11})?$/.test(prefix);
  const create = useMutation({
    mutationFn: () => api<Made>('POST', '/api/admin/lines/codes', { package_id: chosen?.id, count, prefix, valid_days: valid, notes, ...(isStaff && owner ? { owner_id: owner } : {}) }),
    onSuccess: () => { for (const k of ['users', 'me', 'credit-log', 'accounts']) qc.invalidateQueries({ queryKey: [k] }); },
  });
  const made = create.data;
  const credits = (n: number) => t(n === 1 ? 'admin.n_credits_one' : 'admin.n_credits', { n });

  if (made) {
    const copyAll = async () => {
      try {
        await navigator.clipboard.writeText(made.codes.map((c) => `${c.username}\t${c.password}`).join('\n'));
        toast(t('admin.copied_short'));
      } catch (e) { toast((e as Error).message, 'error'); }
    };
    const save = () => saveCsv(`codes-${new Date().toISOString().slice(0, 10)}.csv`, csvText([
      [t('admin.server_url'), t('admin.f_username'), t('admin.f_password'), t('admin.codes_time'), t('admin.codes_use_by')],
      ...made.codes.map((c) => [made.server, c.username, c.password, fromFirstUse(made.days, t), fmtDate(made.use_by, lang)]),
    ]));
    return (
      <Modal open onClose={onClose} width={560} title={t(made.codes.length === 1 ? 'admin.codes_made_one' : 'admin.codes_made', { n: made.codes.length })}
        description={`${fromFirstUse(made.days, t)} · ${t('admin.codes_use_by')} ${fmtDate(made.use_by, lang)}`}
        footer={<><Button icon={<ClipboardCopy />} onClick={copyAll}>{t('admin.codes_copy')}</Button><Button icon={<Download />} onClick={save}>CSV</Button><Button variant="primary" onClick={onClose}>{t('admin.done')}</Button></>}>
        {made.server && <CopyField label={t('admin.server_url')} value={made.server} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied_short')} />}
        <div className="max-h-80 overflow-y-auto rounded-md border border-border" tabIndex={0} role="region" aria-label={t('admin.codes_title')}>
          <table className="w-full text-sm">
            <thead className="sticky top-0 bg-surface-2 text-left text-xs text-muted">
              <tr><th className="px-3 py-2 font-medium">{t('admin.f_username')}</th><th className="px-3 py-2 font-medium">{t('admin.f_password')}</th></tr>
            </thead>
            <tbody className="font-mono">
              {made.codes.map((c) => <tr key={c.id} className="border-t border-border"><td className="px-3 py-2">{c.username}</td><td className="px-3 py-2">{c.password}</td></tr>)}
            </tbody>
          </table>
        </div>
        <p className="text-[13px] text-muted">{t('admin.codes_again')}</p>
      </Modal>
    );
  }
  return (
    <Modal open onClose={onClose} onSubmit={() => create.mutate()} width={560} title={t('admin.codes_title')} description={t('admin.codes_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" icon={<Ticket />} loading={create.isPending} disabled={!chosen || short || !prefixOk}>{t('admin.codes_create')}</Button></>}>
      {create.error && <Alert tone="danger">{(create.error as Error).message}</Alert>}
      {packages.data && choices.length === 0 ? <Alert tone="warning">{t('admin.no_packages')}</Alert> : (
        <Field label={t('admin.col_package')}>
          {(id) => (
            <Select id={id} value={chosen?.id ?? ''} onChange={(e) => setPkg(Number(e.target.value))}>
              {choices.map((p) => <option key={p.id} value={p.id}>{packageLabel(p, t)}</option>)}
            </Select>
          )}
        </Field>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.codes_count')} hint={t('admin.codes_count_hint', { n: MAX_CODES })}>{(id) => <NumberInput id={id} integer min={1} max={MAX_CODES} value={count} onChange={setCount} />}</Field>
        <Field label={t('admin.codes_valid')} hint={t('admin.codes_valid_hint')}>{(id) => <NumberInput id={id} integer min={1} max={1095} value={valid} onChange={setValid} />}</Field>
        <Field label={t('admin.codes_prefix')} hint={t('admin.codes_prefix_hint')} error={prefixOk ? undefined : t('admin.codes_prefix_hint')}>{(id) => <Input id={id} value={prefix} maxLength={12} placeholder="tv-" className="font-mono" onChange={(e) => setPrefix(e.target.value.trim())} />}</Field>
        <Field label={t('admin.f_notes')} hint={t('admin.codes_notes_hint')}>{(id) => <Input id={id} value={notes} maxLength={500} onChange={(e) => setNotes(e.target.value)} />}</Field>
      </div>
      {isStaff && owners.length > 0 && (
        <Field label={t('admin.col_owner')}>
          {(id) => (
            <Select id={id} value={owner} onChange={(e) => setOwner(Number(e.target.value))}>
              <option value={0}>{t('admin.owner_operator')}</option>
              {owners.map((a) => <option key={a.id} value={a.id}>{a.username}</option>)}
            </Select>
          )}
        </Field>
      )}
      {!isStaff && chosen && (
        <div className="space-y-2 rounded-md border border-border bg-surface-2 p-4 text-sm">
          <div className="flex justify-between gap-4"><span className="text-muted">{t('admin.cost')}</span>
            <span className="text-right font-medium tabular-nums">{cost > 0 ? `${credits(cost)} · ${t('admin.balance_after', { n: Number((balance - cost).toFixed(1)) })}` : t(unlimited ? 'admin.plan_free' : 'admin.free')}</span></div>
          {cost > 0 && <p className="text-[13px] text-muted">{t('admin.codes_cost_hint')}</p>}
        </div>
      )}
      {short && <Alert tone="danger">{t('error.insufficient_credits')}</Alert>}
    </Modal>
  );
}
