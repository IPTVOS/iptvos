import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import { Fingerprint, Unplug, Users } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { contains } from '../lib/listState';
import { useAuth } from '../lib/auth';
import { useConnections, useKick } from '../lib/queries';
import { fmtBytes, fmtRelative, shortUA } from '../lib/format';
import { countryName, flag } from '../lib/countries';
import { Badge, Button, EmptyState, Modal, SearchInput, Skeleton, useToast } from '../components/ui';
import { FingerprintModal } from './Fingerprint';
import type { Connection } from '../lib/types';
import type { ReactNode } from 'react';
import { NotPreferred } from './LineDelivery';

/**
 * One connection as a list row: who or what on the left (with badges), the address, network
 * and app below it, when and how much on the right, then the row's buttons – the same row in
 * a channel's viewers and a line's connections.
 */
export function ConnectionRow({ c, title, badges, actions }: { c: Connection; title: ReactNode; badges?: ReactNode; actions?: ReactNode }) {
  const { lang } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2.5 text-[13px]">
      <div className="min-w-0 flex-1">
        <div className="flex items-center gap-2">
          {title}
          {badges}
          {c.server && <Badge>{c.server}</Badge>}
        </div>
        <NotPreferred why={c.not_preferred} />
        <div className="truncate text-xs text-muted" title={c.user_agent}>
          {c.country && <span title={countryName(c.country, lang)}>{flag(c.country)} </span>}{c.ip}{c.isp ? ` · ${c.isp}` : ''} · {shortUA(c.user_agent)}
        </div>
      </div>
      <span className="text-xs text-text-2 tabular">{fmtRelative(c.created, lang)} · {fmtBytes(c.bytes)}</span>
      {actions && <span className="flex gap-1">{actions}</span>}
    </div>
  );
}

/** Disconnects one connection ("Kick"), with the result as a toast. */
export function KickButton({ id }: { id: string }) {
  const { t } = useI18n();
  const kick = useKick();
  const toast = useToast();
  return (
    <Button size="icon-sm" variant="danger-ghost" icon={<Unplug />} aria-label={t('admin.kick')} title={t('admin.kick')} loading={kick.isPending && kick.variables === id}
      onClick={() => kick.mutate(id, { onSuccess: () => toast(t('admin.kicked')), onError: (e) => toast((e as Error).message, 'error') })} />
  );
}

/** Who watches a channel right now: line, address, app, since – with disconnect, and a fingerprint of the whole channel. */
export function StreamViewers({ stream, onClose }: { stream: { id: number; name: string; stream_slug: string }; onClose: () => void }) {
  const { t } = useI18n();
  const { isStaff, canWrite, can } = useAuth();
  const conns = useConnections();
  const [q, setQ] = useState('');
  const [fp, setFp] = useState(false);
  const rows = useMemo(() => (conns.data ?? [])
    .filter((c) => c.stream === stream.stream_slug && !c.preview)
    .filter((c) => contains(`${c.username} ${c.ip} ${c.isp ?? ''} ${c.user_agent}`, q))
    .sort((a, b) => a.username.localeCompare(b.username)), [conns.data, stream.stream_slug, q]);
  const lines = new Set(rows.map((c) => c.user_id)).size;
  if (fp) return <FingerprintModal stream={{ id: stream.id, name: stream.name }} onClose={() => setFp(false)} />;
  return (
    <Modal open onClose={onClose} width={760} title={t('admin.viewers_title', { name: stream.name })}
      description={t('admin.viewers_sub', { n: rows.length, lines })}
      footer={<>
        {isStaff && can('channels', 'write') && rows.length > 0 && <Button icon={<Fingerprint />} onClick={() => setFp(true)} className="mr-auto">{t('admin.viewers_fp_all')}</Button>}
        <Button onClick={onClose}>{t('admin.close')}</Button>
      </>}>
      {!conns.data ? <Skeleton className="h-40" /> : rows.length === 0 && !q ? (
        <EmptyState icon={<Users />} title={t('admin.viewers_none')} description={t('admin.viewers_none_desc')} />
      ) : (
        <div className="space-y-3">
          {(conns.data ?? []).filter((c) => c.stream === stream.stream_slug).length > 8 && <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />}
          <div className="divide-y divide-border rounded-lg border border-border">
            {rows.map((c) => (
              <ConnectionRow key={c.id} c={c}
                title={c.user_id ? <Link to={`/lines/${c.user_id}/edit`} target="_blank" rel="noopener" className="font-medium text-text hover:text-primary">{c.username}</Link>
                  : <span className="font-medium text-muted">{t('admin.unknown_user')}</span>}
                badges={c.fingerprint && <Badge tone="warning"><Fingerprint className="size-3" />{t('admin.fp_badge')}</Badge>}
                actions={canWrite && <KickButton id={c.id} />} />
            ))}
          </div>
        </div>
      )}
    </Modal>
  );
}

/** What a line watches right now: each connection with its channel or title, address, app and since – with disconnect. */
export function LineConnections({ line, onClose }: { line: { id: number; username: string; max_connections: number }; onClose: () => void }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const conns = useConnections();
  const rows = useMemo(() => (conns.data ?? [])
    .filter((c) => c.user_id === line.id && !c.preview)
    .sort((a, b) => a.created.localeCompare(b.created)), [conns.data, line.id]);
  return (
    <Modal open onClose={onClose} width={720} title={t('admin.line_conns_title', { name: line.username })}
      description={t('admin.line_conns_sub', { n: rows.length, max: line.max_connections || '∞' })}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {!conns.data ? <Skeleton className="h-32" /> : rows.length === 0 ? (
        <EmptyState icon={<Users />} title={t('admin.line_conns_none')} />
      ) : (
        <div className="divide-y divide-border rounded-lg border border-border">
          {rows.map((c) => (
            <ConnectionRow key={c.id} c={c}
              title={<span className="truncate font-medium text-text">{c.kind === 'live' || !c.kind ? c.stream_name || c.stream : c.stream}</span>}
              badges={<Badge>{c.kind === 'movie' ? t('admin.movies') : c.kind === 'episode' ? t('admin.series') : t('admin.type_live')}</Badge>}
              actions={canWrite && <KickButton id={c.id} />} />
          ))}
        </div>
      )}
    </Modal>
  );
}
