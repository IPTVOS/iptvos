import { HostFlag } from '../components/HostFlag';
import { useMemo, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, Bot, Clock, Network, Pencil, Plus, Shield, ShieldCheck, ShieldOff, Trash2, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useSelection } from '../lib/listState';
import { dateTime, fmtRelative } from '../lib/format';
import { flag } from '../lib/countries';
import {
  Alert, Badge, Button, Card, CardHeader, DataTable, actionsColumn, FormModal, EmptyState, Field, Input, Menu, SearchInput, Segmented, Select, Textarea, useConfirm, useToast, type Column,
} from '../components/ui';

type RuleKind = 'block_ip' | 'block_asn' | 'allow_ip' | 'allow_asn' | 'block_ua';
interface Rule {
  id: number; kind: RuleKind; value: string; note: string; created_by: string; created_at: string; expires_at: string | null;
  expired: boolean; asn?: number; org?: string; country?: string;
}
interface BanRow { ip: string; reason: string; expires_in: number }
interface SecurityData { rules: Record<RuleKind, Rule[]>; bans: BanRow[]; your_ip: string }

const useSecurity = () => useQuery({ queryKey: ['security'], queryFn: () => api<SecurityData>('GET', '/api/admin/security'), refetchInterval: 30_000 });

const RECOMMENDED_UA = ['python-requests', 'python-urllib', 'scrapy', 'wget', 'curl/', 'go-http-client', 'libwww-perl', 'httpclient', '<empty>'];

export type ListView = 'ips' | 'asns' | 'allow' | 'uas' | 'bans';

/** Counters of the security lists (rules in force, temporary bans). */
export function useSecurityCounts(): Record<ListView, number | undefined> {
  const d = useSecurity().data;
  const n = (k: RuleKind) => d?.rules[k].filter((r) => !r.expired).length || undefined;
  return {
    ips: n('block_ip'), asns: n('block_asn'), uas: n('block_ua'), bans: d?.bans.length || undefined,
    allow: ((n('allow_ip') ?? 0) + (n('allow_asn') ?? 0)) || undefined,
  };
}

/** One security list: blocked IPs and networks, the never-block list, blocked user agents or the temporary bans. */
export function SecurityListView({ view }: { view: ListView }) {
  const { t } = useI18n();
  const sec = useSecurity();
  const d = sec.data;
  if (sec.isLoadingError) return <Alert tone="danger">{(sec.error as Error).message}</Alert>;
  if (!d) return <Card className="h-64 animate-pulse">{null}</Card>;
  switch (view) {
    case 'ips': return <RuleTable data={d} kinds={['block_ip']} icon={<Ban />} title={t('admin.sec_ips_title')} sub={t('admin.sec_ips_sub', { ip: d.your_ip })} />;
    case 'asns': return <RuleTable data={d} kinds={['block_asn']} icon={<Network />} title={t('admin.sec_asns_title')} sub={t('admin.sec_asns_sub')} />;
    case 'allow': return <RuleTable data={d} kinds={['allow_ip', 'allow_asn']} icon={<ShieldCheck />} title={t('admin.sec_allow_title')} sub={t('admin.sec_allow_sub')} />;
    case 'uas': return <RuleTable data={d} kinds={['block_ua']} icon={<Bot />} title={t('admin.sec_uas_title')} sub={t('admin.sec_uas_sub')} recommended={RECOMMENDED_UA} />;
    case 'bans': return <BansTable bans={d.bans} />;
  }
}

const kindLabel = (k: RuleKind, t: (k: string) => string) =>
  t(k === 'block_ip' || k === 'allow_ip' ? 'admin.sec_kind_ip' : k === 'block_ua' ? 'admin.sec_kind_ua' : 'admin.sec_kind_asn');

function RuleTable({ data, kinds, icon, title, sub, recommended }: {
  data: SecurityData; kinds: RuleKind[]; icon: ReactNode; title: string; sub: string; recommended?: string[];
}) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [q, setQ] = useState('');
  const { selection, ids: selectedIds, clear: clearSelection, count } = useSelection();
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<Rule | null>(null);
  const rows = useMemo(() => {
    const all = kinds.flatMap((k) => data.rules[k]);
    const s = q.trim().toLowerCase();
    return s ? all.filter((r) => `${r.value} ${r.note} ${r.org ?? ''} ${r.created_by}`.toLowerCase().includes(s)) : all;
  }, [data, kinds, q]);
  const done = () => { qc.invalidateQueries({ queryKey: ['security'] }); clearSelection(); };
  const onError = (e: Error) => toast(e.message, 'error');
  const del = useMutation({ mutationFn: (ids: number[]) => api<{ deleted: number }>('POST', '/api/admin/security/rules/delete', { ids }), onSuccess: (r) => { done(); toast(t('admin.sec_deleted', { n: r.deleted })); }, onError });
  const flush = useMutation({
    mutationFn: async () => { let n = 0; for (const k of kinds) n += (await api<{ deleted: number }>('POST', '/api/admin/security/flush', { kind: k })).deleted; return n; },
    onSuccess: (n) => { done(); toast(t('admin.sec_deleted', { n })); },
    onError,
  });
  const addMany = useMutation({
    mutationFn: (values: string[]) => api<{ added: number }>('POST', '/api/admin/security/rules', { kind: kinds[0], values, note: t('admin.sec_recommended') }),
    onSuccess: (r) => { done(); toast(t('admin.sec_added', { n: r.added })); },
    onError,
  });
  const askDelete = async (ids: number[]) => {
    if (await confirm({ title: t('admin.sec_delete_title', { n: ids.length }), description: t('admin.sec_delete_desc'), confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true })) del.mutate(ids);
  };
  const total = kinds.reduce((a, k) => a + data.rules[k].length, 0);

  const columns: Column<Rule>[] = [
    {
      key: 'value', header: kinds.length > 1 ? t('admin.sec_col_entry') : kindLabel(kinds[0], t), sortValue: (r) => r.value,
      cell: (r) => (
        <span className="flex flex-wrap items-center gap-2">
          <code className="text-[13px] font-medium text-text">{r.kind.endsWith('asn') ? `AS${r.value}` : r.value}</code>
          {kinds.length > 1 && <Badge>{kindLabel(r.kind, t)}</Badge>}
          {r.expired && <Badge tone="warning">{t('admin.sec_expired')}</Badge>}
        </span>
      ),
    },
    ...(kinds.some((k) => k.endsWith('ip')) ? [{
      key: 'net', header: t('admin.sec_col_network'), hideBelow: 'md' as const,
      cell: (r: Rule) => r.org ? <span className="text-[13px] text-text-2">{r.country && `${flag(r.country)} `}{r.org}{r.asn ? <span className="text-muted"> · AS{r.asn}</span> : null}</span> : <span className="text-muted">–</span>,
    }] : []),
    { key: 'note', header: t('admin.sec_col_note'), cell: (r) => r.note ? <span className="text-[13px] text-text-2">{r.note}</span> : <span className="text-muted">–</span> },
    { key: 'by', header: t('admin.sec_col_by'), hideBelow: 'lg', cell: (r) => <span className="text-[13px] text-text-2">{r.created_by || '–'}</span> },
    { key: 'at', header: t('admin.sec_col_added'), hideBelow: 'sm', sortValue: (r) => r.created_at, cell: (r) => <span className="text-[13px] text-text-2">{fmtRelative(r.created_at, lang)}</span> },
    {
      key: 'exp', header: t('admin.sec_col_expires'), hideBelow: 'md', sortValue: (r) => r.expires_at ?? '9999',
      cell: (r) => r.expires_at ? <span className={r.expired ? 'text-[13px] text-warning' : 'text-[13px] text-text-2'}>{fmtRelative(r.expires_at, lang)}</span> : <span className="text-[13px] text-muted">{t('admin.sec_never')}</span>,
    },
    actionsColumn(t('admin.actions'), (r) => canWrite && <Menu label={t('admin.actions')} items={[
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEditing(r) },
        'separator',
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => askDelete([r.id]) },
      ]} />,
    ),
  ];

  return (
    <Card>
      <CardHeader icon={icon} title={title} description={sub} actions={canWrite && (
        <>
          {recommended && <Button size="sm" loading={addMany.isPending} onClick={() => addMany.mutate(recommended)}>{t('admin.add_recommended')}</Button>}
          <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.sec_add')}</Button>
        </>
      )} />
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-4 py-2.5">
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
        <span className="flex-1" />
        {canWrite && count > 0 && (
          <Button size="sm" variant="danger" icon={<Trash2 />} loading={del.isPending} onClick={() => askDelete(selectedIds)}>
            {t('admin.sec_delete_selected', { n: count })}
          </Button>
        )}
        {canWrite && total > 0 && (
          <Button size="sm" variant="danger-ghost" icon={<ShieldOff />} loading={flush.isPending}
            onClick={async () => {
              if (await confirm({ title: t('admin.sec_flush_title', { name: title }), description: t('admin.sec_flush_desc', { n: total }), confirmLabel: t('admin.sec_flush'), cancelLabel: t('admin.cancel'), danger: true })) flush.mutate();
            }}>{t('admin.sec_flush')}</Button>
        )}
      </div>
      <DataTable rows={rows} columns={columns} rowKey={(r) => r.id} defaultSort={{ key: 'at', dir: 'desc' }}
        selection={canWrite ? selection : undefined}
        empty={<EmptyState icon={<Shield />} title={q ? t('admin.no_results') : t('admin.sec_empty')} description={q ? undefined : sub} />} />
      {adding && <AddDrawer kinds={kinds} title={title} onClose={() => setAdding(false)} />}
      {editing && <EditDrawer rule={editing} onClose={() => setEditing(null)} />}
    </Card>
  );
}

const EXPIRY = [0, 1, 24, 24 * 7, 24 * 30, 24 * 90];

/** keep: the expiry an entry has, offered as "unchanged" (value -1). */
function ExpirySelect({ value, onChange, keep }: { value: number; onChange: (h: number) => void; keep?: string }) {
  const { t } = useI18n();
  return (
    <Field label={t('admin.sec_expiry')} hint={t('admin.sec_expiry_hint')}>
      {(id) => (
        <Select id={id} value={value} onChange={(e) => onChange(Number(e.target.value))}>
          {keep && <option value={-1}>{t('admin.sec_expiry_keep', { date: dateTime(keep) })}</option>}
          {EXPIRY.map((h) => <option key={h} value={h}>{h === 0 ? t('admin.sec_never') : h < 24 ? t('admin.sec_n_hours', { n: h }) : t('admin.n_days', { n: h / 24 })}</option>)}
        </Select>
      )}
    </Field>
  );
}

function AddDrawer({ kinds, title, onClose }: { kinds: RuleKind[]; title: string; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [kind, setKind] = useState<RuleKind>(kinds[0]);
  const [text, setText] = useState('');
  const [note, setNote] = useState('');
  const [hours, setHours] = useState(0);
  const isUA = kind === 'block_ua'; // a user agent may contain commas and semicolons
  const [result, setResult] = useState<{ invalid: string[] } | null>(null);
  const save = useMutation({
    mutationFn: () => api<{ added: number; skipped: number; invalid: string[] }>('POST', '/api/admin/security/rules', { kind, values: text.split(isUA ? '\n' : /[\n,;]+/), note, expires_hours: hours }),
  });
  const submit = async () => {
    const r = await save.mutateAsync();
    qc.invalidateQueries({ queryKey: ['security'] });
    toast(t('admin.sec_added', { n: r.added }) + (r.skipped ? ` · ${t('admin.sec_skipped', { n: r.skipped })}` : ''));
    if (r.invalid.length) { setResult({ invalid: r.invalid }); return false; } // stays open with the list
  };
  const placeholder = kind.endsWith('asn') ? 'AS13335\n16509' : isUA ? 'python-requests\ncurl/' : '203.0.113.7\n198.51.100.0/24';
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={480} title={t('admin.sec_add_title', { name: title })}
      submitLabel={t('admin.sec_add')} submitDisabled={!text.trim()} success={false}>
      {result && <Alert tone="warning" title={t('admin.sec_invalid', { n: result.invalid.length })}><code className="text-[13px] break-all">{result.invalid.join(', ')}</code></Alert>}
      {kinds.length > 1 && (
        <Field label={t('admin.sec_type')}>
          {() => <Segmented value={kind} onChange={setKind} options={kinds.map((k) => ({ value: k, label: kindLabel(k, t) }))} />}
        </Field>
      )}
      <Field label={t('admin.sec_values')} hint={t(isUA ? 'admin.sec_values_ua_hint' : kind.endsWith('asn') ? 'admin.sec_values_asn_hint' : 'admin.sec_values_ip_hint')}>
        {(id) => <Textarea id={id} rows={8} value={text} onChange={(e) => setText(e.target.value)} placeholder={placeholder} className="font-mono text-[13px]" autoFocus />}
      </Field>
      <Field label={t('admin.sec_col_note')}>{(id) => <Input id={id} value={note} maxLength={300} onChange={(e) => setNote(e.target.value)} placeholder={t('admin.sec_note_ph')} />}</Field>
      <ExpirySelect value={hours} onChange={setHours} />
    </FormModal>
  );
}

function EditDrawer({ rule, onClose }: { rule: Rule; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [note, setNote] = useState(rule.note);
  const [hours, setHours] = useState(rule.expires_at ? -1 : 0);
  const save = useMutation({
    mutationFn: () => api('PATCH', `/api/admin/security/rules/${rule.id}`, { note, expires_hours: hours < 0 ? undefined : hours }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['security'] }); },
  });
  return (
    <FormModal onClose={onClose} onSubmit={() => save.mutateAsync()} saving={save.isPending} width={440} title={rule.kind.endsWith('asn') ? `AS${rule.value}` : rule.value}>
      <Field label={t('admin.sec_col_note')}>{(id) => <Input id={id} value={note} maxLength={300} onChange={(e) => setNote(e.target.value)} />}</Field>
      <ExpirySelect value={hours} onChange={setHours} keep={rule.expires_at ?? undefined} />
      {hours > 0 && <p className="text-[13px] text-muted">{t('admin.sec_expiry_from_now')}</p>}
    </FormModal>
  );
}

function BansTable({ bans }: { bans: BanRow[] }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const onError = (e: Error) => toast(e.message, 'error');
  const unban = useMutation({ mutationFn: (ip: string) => api('DELETE', `/api/admin/security/bans/${encodeURIComponent(ip)}`), onSuccess: (_, ip) => { qc.invalidateQueries({ queryKey: ['security'] }); toast(t('admin.unbanned', { ip })); }, onError });
  const flush = useMutation({ mutationFn: () => api<{ deleted: number }>('POST', '/api/admin/security/flush', { kind: 'bans' }), onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['security'] }); toast(t('admin.sec_deleted', { n: r.deleted })); }, onError });
  const columns: Column<BanRow>[] = [
    { key: 'ip', header: t('admin.col_ip'), sortValue: (b) => b.ip, cell: (b) => <span className="inline-flex items-center gap-1.5"><HostFlag host={b.ip} /><code className="text-[13px] font-medium">{b.ip}</code></span> },
    { key: 'reason', header: t('admin.reason'), cell: (b) => <Badge tone="danger">{t(`admin.ban_${b.reason}`)}</Badge> },
    { key: 'exp', header: t('admin.expires'), sortValue: (b) => b.expires_in, cell: (b) => <span className="flex items-center gap-1.5 text-[13px] text-text-2"><Clock className="size-3.5" />{t('admin.in_minutes', { n: Math.max(1, Math.round(b.expires_in / 60)) })}</span> },
    {
      key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, align: 'right',
      cell: (b) => canWrite && <Button size="sm" variant="ghost" icon={<Undo2 />} onClick={() => unban.mutate(b.ip)}>{t('admin.unban')}</Button>,
    },
  ];
  return (
    <Card>
      <CardHeader icon={<Clock />} title={t('admin.banned_ips')} description={t('admin.banned_ips_sub')} actions={canWrite && bans.length > 0 && (
        <Button size="sm" variant="danger-ghost" icon={<ShieldOff />} loading={flush.isPending}
          onClick={async () => {
            if (await confirm({ title: t('admin.sec_flush_bans'), description: t('admin.sec_flush_desc', { n: bans.length }), confirmLabel: t('admin.sec_flush'), cancelLabel: t('admin.cancel'), danger: true })) flush.mutate();
          }}>{t('admin.sec_flush')}</Button>
      )} />
      <DataTable rows={bans} columns={columns} rowKey={(b) => b.ip} empty={<EmptyState icon={<ShieldCheck />} title={t('admin.no_bans')} />} />
    </Card>
  );
}
