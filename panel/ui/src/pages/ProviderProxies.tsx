import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, ClipboardList, Layers, Pencil, Plus, ShieldCheck, Trash2, Waypoints, X } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { countryName } from '../lib/countries';
import type { ProxyCheck, ProxyGroup, SourceProxy, SourceProxyList, SourceProxyOn } from '../lib/types';
import {
  Alert, Badge, Button, Card, CardHeader, DataTable, actionsColumn, EmptyState, Field, FormModal, Input, NumberInput, PasswordInput, Select, Switch, Textarea,
  useDeleteAction, useToast, type Column,
} from '../components/ui';

/** The operator's source proxies and their groups, with each proxy's state on the servers. */
export function useSourceProxies(enabled = true) {
  return useQuery({ queryKey: ['source-proxies'], enabled, refetchInterval: 15_000, queryFn: () => api<SourceProxyList>('GET', '/api/admin/providers/proxies') });
}

const KINDS = ['http', 'https', 'socks5'] as const;

/** Why a proxy was set aside or its check failed, in words. */
function useWhy() {
  const { t } = useI18n();
  const text: Record<string, string> = {
    unreachable: t('admin.sproxy_why_unreachable'), silent: t('admin.sproxy_why_silent'), tls: t('admin.sproxy_why_tls'), login: t('admin.sproxy_why_login'),
    private: t('admin.sproxy_why_private'), protocol: t('admin.sproxy_why_protocol'),
    exit_unknown: t('admin.sproxy_why_exit_unknown'),
  };
  return (why: string) => text[why] ?? why;
}

function State({ p }: { p: SourceProxy }) {
  const { t, lang } = useI18n();
  const why = useWhy();
  if (!p.enabled) return <Badge>{t('admin.sproxy_off')}</Badge>;
  const aside = p.on.filter((o) => o.aside);
  const notes = p.on.filter((o) => o.aside || o.refused);
  const server = (o: SourceProxyOn) => o.server_id ? o.server_name : t('admin.sproxy_this_panel');
  return (
    <div className="min-w-0">
      {aside.length > 0 ? <Badge tone="warning" dot>{t('admin.sproxy_aside')}</Badge>
        : p.on.some((o) => o.last_ok) ? <Badge tone="success" dot>{t('admin.sproxy_works')}</Badge> : <Badge>{t('admin.sproxy_unused')}</Badge>}
      {notes.map((o) => (
        <div key={o.server_id} className="mt-0.5 max-w-64 text-xs whitespace-normal text-muted">
          {o.aside ? t('admin.sproxy_aside_on', { server: server(o), since: o.since ? fmtRelative(o.since, lang) : '–', why: why(o.why ?? '') })
            : t('admin.sproxy_skips', { server: server(o), n: o.refused ?? 0 })}
        </div>
      ))}
    </div>
  );
}

/** The outcome of a check in one line, and the address it goes out from. */
function useCheckText() {
  const { t, lang } = useI18n();
  const why = useWhy();
  return (c: ProxyCheck) => {
    const exit = [c.exit_country && countryName(c.exit_country, lang), c.exit_ip].filter(Boolean).join(' · ');
    return {
      result: c.ok ? t('admin.sproxy_check_ok', { ms: c.ms }) : t('admin.sproxy_check_failed', { why: why(c.why ?? '') }),
      exit: c.ok ? (exit ? t('admin.sproxy_exit', { exit }) : why(c.why || 'exit_unknown')) : '',
    };
  };
}

function LastCheck({ p }: { p: SourceProxy }) {
  const { t, lang } = useI18n();
  const text = useCheckText();
  if (!p.checked_at || p.check_ok === null) return <span className="text-muted">{t('admin.sproxy_never_checked')}</span>;
  const { result, exit } = text({ ok: p.check_ok, ms: p.check_ms, why: p.check_error, exit_ip: p.exit_ip, exit_country: p.exit_country });
  return (
    <div className="min-w-0">
      <div className={p.check_ok ? 'text-text-2' : 'max-w-64 whitespace-normal text-danger'}>{result}</div>
      <div className="max-w-56 truncate text-xs text-muted" title={exit || undefined}>{exit}{exit && ' · '}{fmtRelative(p.checked_at, lang)}</div>
    </div>
  );
}

export function ProxiesTab() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const deleteWith = useDeleteAction();
  const q = useSourceProxies();
  const [edit, setEdit] = useState<SourceProxy | 'new' | null>(null);
  const [paste, setPaste] = useState(false);
  const [group, setGroup] = useState<ProxyGroup | 'new' | null>(null);
  const done = () => { qc.invalidateQueries({ queryKey: ['source-proxies'] }); qc.invalidateQueries({ queryKey: ['providers'] }); };
  const checkText = useCheckText();
  const check = useMutation({
    mutationFn: (id: number) => api<ProxyCheck>('POST', `/api/admin/providers/proxies/${id}/check`),
    onSuccess: (c, id) => { const { result, exit } = checkText(c); toast([`${nameOf(id)}: ${result}`, exit].filter(Boolean).join(' · '), c.ok ? 'success' : 'error'); },
    onSettled: done,
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const proxies = q.data?.proxies ?? [];
  const groups = q.data?.groups ?? [];
  const nameOf = (id: number) => proxies.find((p) => p.id === id)?.name ?? `#${id}`;

  /** The providers that lose a way out when the proxy goes: those that use it alone, and those of its groups. */
  const usersOf = (p: SourceProxy) => [...new Map([...p.used_by, ...groups.filter((g) => g.proxies.includes(p.id)).flatMap((g) => g.used_by)].map((u) => [u.id, u])).values()];
  /** Goes on only for the providers named here: one that uses it since then is reported instead. */
  const force = (users: { id: number }[]) => users.length ? `?force=1&seen=${users.map((u) => u.id).join(',')}` : '';
  const removeProxy = (p: SourceProxy) => {
    const users = usersOf(p);
    return deleteWith({
      title: t('admin.sproxy_delete_title', { name: p.name }),
      description: users.length ? t('admin.sproxy_delete_used', { providers: users.map((u) => u.name).join(', ') }) : t('admin.sproxy_delete_desc'),
      action: async () => { try { await api('DELETE', `/api/admin/providers/proxies/${p.id}${force(users)}`); } finally { done(); } },
    });
  };
  const removeGroup = (g: ProxyGroup) => deleteWith({
    title: t('admin.sproxy_group_delete_title', { name: g.name }),
    description: g.used_by.length ? t('admin.sproxy_group_delete_used', { providers: g.used_by.map((u) => u.name).join(', ') }) : t('admin.sproxy_group_delete_desc'),
    action: async () => { try { await api('DELETE', `/api/admin/providers/proxy-groups/${g.id}${force(g.used_by)}`); } finally { done(); } },
  });

  const columns: Column<SourceProxy>[] = [
    {
      key: 'name', header: t('admin.sproxy_col_proxy'), sortValue: (p) => p.name,
      cell: (p) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="font-medium text-text">{p.name}</span>
            <Badge>{p.kind.toUpperCase()}</Badge>
            {p.country && <Badge>{p.country}</Badge>}
          </div>
          <code className="text-xs text-muted">{p.username ? `${p.username}@` : ''}{p.host.includes(':') ? `[${p.host}]` : p.host}:{p.port}</code>
        </div>
      ),
    },
    { key: 'state', header: t('admin.sproxy_col_state'), cell: (p) => <><State p={p} /><div className="mt-1 text-xs md:hidden"><LastCheck p={p} /></div></> },
    { key: 'check', header: t('admin.sproxy_col_check'), hideBelow: 'md', cell: (p) => <LastCheck p={p} /> },
    {
      key: 'conns', header: t('admin.col_connections'), align: 'right', hideBelow: 'sm', sortValue: (p) => p.open,
      cell: (p) => <span className="tabular">{p.open} / {p.max_connections || '∞'}</span>,
    },
    {
      key: 'used', header: t('admin.sproxy_col_used'), hideBelow: 'lg',
      cell: (p) => {
        const parts = [...p.used_by.map((u) => u.name), ...groups.filter((g) => g.proxies.includes(p.id)).map((g) => g.name)];
        return parts.length ? <div className="max-w-56 truncate text-text-2" title={parts.join(', ')}>{parts.join(', ')}</div> : <span className="text-muted">{t('admin.sproxy_nobody')}</span>;
      },
    },
    actionsColumn(t('admin.actions'), (p) => (
      <div className="flex items-center justify-end gap-1">
        {canWrite && <Button size="sm" variant="ghost" icon={<ShieldCheck />} loading={check.isPending && check.variables === p.id} onClick={() => check.mutate(p.id)}>{t('admin.sproxy_check')}</Button>}
        {canWrite && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={() => setEdit(p)} />}
        {canWrite && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')} title={t('admin.delete')} onClick={() => removeProxy(p)} />}
      </div>
    ), 'w-28'),
  ];
  const groupColumns: Column<ProxyGroup>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (g) => g.name,
      cell: (g) => (
        <div className="flex flex-wrap items-center gap-2">
          <span className="font-medium text-text">{g.name}</span>
          <Badge>{g.mode === 'shared' ? t('admin.sproxy_mode_shared') : t('admin.sproxy_mode_ordered')}</Badge>
          {g.direct && <Badge tone="warning">{t('admin.sproxy_direct_flag')}</Badge>}
        </div>
      ),
    },
    {
      key: 'proxies', header: t('admin.sproxy_tab'),
      cell: (g) => {
        const names = g.proxies.map(nameOf);
        return names.length ? <div className="max-w-72 truncate text-text-2" title={names.join(', ')}>{names.join(', ')}</div> : <span className="text-muted">–</span>;
      },
    },
    {
      key: 'used', header: t('admin.sproxy_col_used'), hideBelow: 'md',
      cell: (g) => g.used_by.length ? <div className="max-w-56 truncate text-text-2">{g.used_by.map((u) => u.name).join(', ')}</div> : <span className="text-muted">{t('admin.sproxy_nobody')}</span>,
    },
    actionsColumn(t('admin.actions'), (g) => (
      <div className="flex items-center justify-end gap-1">
        {canWrite && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={() => setGroup(g)} />}
        {canWrite && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')} title={t('admin.delete')} onClick={() => removeGroup(g)} />}
      </div>
    ), 'w-28'),
  ];

  return (
    <>
      <Card className="mb-4">
        <CardHeader icon={<Waypoints />} title={t('admin.sproxy_tab')} description={t('admin.sproxy_sub')}
          actions={canWrite && <>
            <Button icon={<ClipboardList />} onClick={() => setPaste(true)}>{t('admin.sproxy_paste')}</Button>
            <Button variant="primary" icon={<Plus />} onClick={() => setEdit('new')}>{t('admin.sproxy_new')}</Button>
          </>} />
        <DataTable rows={q.data?.proxies} columns={columns} rowKey={(p) => p.id} loading={q.isLoading}
          empty={<EmptyState icon={<Waypoints />} title={t('admin.sproxy_empty')} description={t('admin.sproxy_empty_sub')} />} />
      </Card>
      <Card>
        <CardHeader icon={<Layers />} title={t('admin.sproxy_groups')} description={t('admin.sproxy_groups_sub')}
          actions={canWrite && <Button icon={<Plus />} onClick={() => setGroup('new')}>{t('admin.sproxy_group_new')}</Button>} />
        <DataTable rows={q.data?.groups} columns={groupColumns} rowKey={(g) => g.id} loading={q.isLoading}
          empty={<EmptyState icon={<Layers />} title={t('admin.sproxy_group_empty')} description={t('admin.sproxy_groups_sub')} />} />
      </Card>
      <p className="mt-3 text-xs text-muted">{t('admin.sproxy_not_all')}</p>
      {edit && <ProxyModal key={edit === 'new' ? 'new' : edit.id} proxy={edit === 'new' ? undefined : edit} onClose={() => setEdit(null)} onDone={done} />}
      {paste && <PasteModal onClose={() => setPaste(false)} onDone={done} />}
      {group && <GroupModal key={group === 'new' ? 'new' : group.id} group={group === 'new' ? undefined : group} proxies={proxies} onClose={() => setGroup(null)} onDone={done} />}
    </>
  );
}

function KindSelect({ id, value, onChange }: { id?: string; value: string; onChange: (v: string) => void }) {
  const { t } = useI18n();
  return (
    <Select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
      {KINDS.map((k) => <option key={k} value={k}>{k === 'socks5' ? t('admin.sproxy_kind_socks5') : k.toUpperCase()}</option>)}
    </Select>
  );
}

function ProxyModal({ proxy, onClose, onDone }: { proxy?: SourceProxy; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const [name, setName] = useState(proxy?.name ?? '');
  const [kind, setKind] = useState<string>(proxy?.kind ?? 'http');
  const [host, setHost] = useState(proxy?.host ?? '');
  const [port, setPort] = useState(proxy?.port ?? 8080);
  const [user, setUser] = useState(proxy?.username ?? '');
  const [pass, setPass] = useState('');
  const [removePass, setRemovePass] = useState(false);
  const [country, setCountry] = useState(proxy?.country ?? '');
  const [max, setMax] = useState(proxy?.max_connections ?? 0);
  const [enabled, setEnabled] = useState(proxy?.enabled ?? true);
  // the stored password belongs to the proxy at the stored address
  const moved = !!proxy?.has_password && (host.trim().toLowerCase() !== proxy.host.toLowerCase() || port !== proxy.port);

  const submit = async () => {
    if (!host.trim() || (proxy && !name.trim())) throw new Error(t('admin.required'));
    const body: Record<string, unknown> = { name: name.trim(), kind, host: host.trim(), port, username: user, country: country.trim(), max_connections: max, enabled };
    if (pass) body.password = pass;
    else if (removePass) body.password = '';
    await (proxy ? api('PATCH', `/api/admin/providers/proxies/${proxy.id}`, body) : api('POST', '/api/admin/providers/proxies', body));
    onDone();
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} width={540} title={proxy ? proxy.name : t('admin.sproxy_new')} description={t('admin.sproxy_sub')}>
      <Field label={t('admin.col_name')} required={!!proxy} hint={proxy ? undefined : t('admin.sproxy_name_hint')}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />}</Field>
      <Field label={t('admin.sproxy_f_kind')}>{(id) => <KindSelect id={id} value={kind} onChange={setKind} />}</Field>
      <div className="grid gap-4 sm:grid-cols-[1fr_8rem]">
        <Field label={t('admin.sproxy_f_host')} required hint={t('admin.sproxy_f_host_hint')}>{(id) => <Input id={id} value={host} onChange={(e) => setHost(e.target.value)} placeholder="proxy.example.com" autoComplete="off" className="font-mono text-[13px]" />}</Field>
        <Field label={t('admin.sproxy_f_port')} required>{(id) => <NumberInput id={id} value={port} onChange={setPort} min={1} max={65535} integer />}</Field>
      </div>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.sproxy_f_user')}>{(id) => <Input id={id} value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" />}</Field>
        <Field label={t('admin.sproxy_f_pass')} required={moved && !removePass} hint={moved && !removePass ? t('admin.sproxy_pass_again') : undefined}>{(id) => <PasswordInput id={id} value={pass} onChange={setPass} autoComplete="new-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} placeholder={proxy?.has_password && !moved ? t('admin.sproxy_pass_keep') : undefined} />}</Field>
      </div>
      {proxy?.has_password && !pass && <Switch checked={removePass} onChange={setRemovePass} label={t('admin.sproxy_pass_remove')} />}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.sproxy_f_country')} hint={t('admin.sproxy_f_country_hint')}>{(id) => <Input id={id} value={country} onChange={(e) => setCountry(e.target.value.toUpperCase())} maxLength={2} placeholder="DE" className="w-24!" />}</Field>
        <Field label={t('admin.sproxy_f_max')} hint={t('admin.sproxy_f_max_hint')}>{(id) => <NumberInput id={id} value={max} onChange={setMax} min={0} max={100000} integer />}</Field>
      </div>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.sproxy_f_enabled_desc')} />
    </FormModal>
  );
}

function PasteModal({ onClose, onDone }: { onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [kind, setKind] = useState('http');
  const [list, setList] = useState('');
  const [bad, setBad] = useState<number[]>([]);

  const submit = async () => {
    const res = await api<{ added: number; existing: number; bad_lines: number[] }>('POST', '/api/admin/providers/proxies/import', { kind, secret_list: list });
    onDone();
    toast(t('admin.sproxy_paste_done', { added: res.added, existing: res.existing }));
    if (res.bad_lines.length) {
      // the lines that were read are in; what is left in the field are the ones to correct
      const lines = list.split('\n');
      setList(res.bad_lines.map((n) => lines[n - 1]).join('\n'));
      setBad(res.bad_lines);
      throw new Error(t('admin.sproxy_paste_bad', { lines: res.bad_lines.join(', ') }));
    }
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} width={540} title={t('admin.sproxy_paste_title')} description={t('admin.sproxy_paste_sub')} success={false} submitDisabled={!list.trim()}>
      <Field label={t('admin.sproxy_paste_kind')}>{(id) => <KindSelect id={id} value={kind} onChange={setKind} />}</Field>
      <Field label={t('admin.sproxy_tab')} required>
        {(id) => <Textarea id={id} value={list} onChange={(e) => { setList(e.target.value); setBad([]); }} rows={8} autoComplete="off" spellCheck={false} className="font-mono text-[13px]"
          placeholder={'192.0.2.10:8080\n192.0.2.11:8080:user:password\nsocks5://user:password@proxy.example.com:1080'} />}
      </Field>
      {bad.length > 0 && <Alert tone="warning">{t('admin.sproxy_paste_left')}</Alert>}
    </FormModal>
  );
}

function GroupModal({ group, proxies, onClose, onDone }: { group?: ProxyGroup; proxies: SourceProxy[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const [name, setName] = useState(group?.name ?? '');
  const [mode, setMode] = useState(group?.mode ?? 'ordered');
  const [direct, setDirect] = useState(group?.direct ?? false);
  const [members, setMembers] = useState<number[]>(group?.proxies ?? []);
  const rest = proxies.filter((p) => !members.includes(p.id));
  const move = (i: number, by: number) => setMembers((m) => { const n = [...m]; [n[i], n[i + by]] = [n[i + by], n[i]]; return n; });

  const submit = async () => {
    if (!name.trim()) throw new Error(t('admin.required'));
    const body = { name: name.trim(), mode, direct, proxies: members };
    await (group ? api('PUT', `/api/admin/providers/proxy-groups/${group.id}`, body) : api('POST', '/api/admin/providers/proxy-groups', body));
    onDone();
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} width={540} title={group ? group.name : t('admin.sproxy_group_new')} description={t('admin.sproxy_groups_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />}</Field>
      <Field label={t('admin.sproxy_group_mode')} hint={mode === 'shared' ? t('admin.sproxy_mode_shared_desc') : t('admin.sproxy_mode_ordered_desc')}>
        {(id) => (
          <Select id={id} value={mode} onChange={(e) => setMode(e.target.value as ProxyGroup['mode'])}>
            <option value="ordered">{t('admin.sproxy_mode_ordered')}</option>
            <option value="shared">{t('admin.sproxy_mode_shared')}</option>
          </Select>
        )}
      </Field>
      <Field label={t('admin.sproxy_tab')}>
        {(id) => (
          <div className="space-y-2">
            {members.length > 0 && (
              <ul className="divide-y divide-border rounded-md border border-border">
                {members.map((m, i) => {
                  const p = proxies.find((x) => x.id === m);
                  return (
                    <li key={m} className="flex items-center gap-2 p-2">
                      <span className="tabular w-5 text-right text-xs text-muted">{i + 1}</span>
                      <span className="min-w-0 flex-1 truncate">{p?.name ?? `#${m}`}</span>
                      {p && !p.enabled && <Badge>{t('admin.sproxy_off')}</Badge>}
                      <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.move_up')} title={t('admin.move_up')} disabled={i === 0} onClick={() => move(i, -1)} />
                      <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.move_down')} title={t('admin.move_down')} disabled={i === members.length - 1} onClick={() => move(i, 1)} />
                      <Button size="icon-sm" variant="ghost" icon={<X />} aria-label={t('admin.remove')} title={t('admin.remove')} onClick={() => setMembers((l) => l.filter((x) => x !== m))} />
                    </li>
                  );
                })}
              </ul>
            )}
            <Select id={id} value="" disabled={rest.length === 0} onChange={(e) => { const v = Number(e.target.value); if (v) setMembers((l) => [...l, v]); }}>
              <option value="">{t('admin.sproxy_group_add')}</option>
              {rest.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
            </Select>
          </div>
        )}
      </Field>
      <Switch checked={direct} onChange={setDirect} label={t('admin.sproxy_group_direct')} description={t('admin.sproxy_group_direct_desc')} />
      {direct && <Alert tone="warning">{t('admin.sproxy_group_direct_warn')}</Alert>}
    </FormModal>
  );
}
