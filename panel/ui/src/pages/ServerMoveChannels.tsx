import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRightLeft, Network } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { ENGINE_KEY, type EngineServer } from './EngineSettings';
import { useEngineServers } from './ChannelEngineServers';
import { Alert, Button, Card, CardBody, CardHeader, Field, Modal, Select, Skeleton, useToast } from '../components/ui';

// A server's page › Settings › "Move its channels to …": every channel whose
// server list names this server gets another server in its place (the same
// position, source and relays). The window shows first what would move and
// what stays, with why; nothing changes before Move.

type Moved = { id: number; name: string; why?: 'files' | 'update' | 'list' };
type Plan = { move: Moved[]; total: number; stay: Moved[]; stay_total: number; to_offline: boolean; archives: number; delays: number; encoders: number };

export function MoveChannelsCard({ s, disabled }: { s: EngineServer; disabled?: boolean }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const others = (useEngineServers() ?? []).filter((x) => x.id !== s.id);
  return (
    <Card>
      <CardHeader icon={<Network />} accent="teal" title={t('admin.srv_move_title')} />
      <CardBody className="space-y-3">
        <p className="text-[13px] text-text-2">{t('admin.srv_move_desc')}</p>
        <div><Button icon={<ArrowRightLeft />} disabled={disabled || others.length === 0} onClick={() => setOpen(true)}
          title={others.length === 0 ? t('admin.srv_move_no_other') : undefined}>{t('admin.srv_move_button')}</Button></div>
        {others.length === 0 && <p className="text-xs text-muted">{t('admin.srv_move_no_other')}</p>}
      </CardBody>
      {open && <MoveChannels s={s} others={others} onClose={() => setOpen(false)} />}
    </Card>
  );
}

function MoveChannels({ s, others, onClose }: { s: EngineServer; others: { id: number; name: string }[]; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [to, setTo] = useState(0);
  const path = `/api/admin/engine/servers/${s.id}/move-channels`;
  const q = useQuery({ queryKey: ['engine-move-channels', s.id, to], enabled: to > 0, queryFn: () => api<Plan>('GET', `${path}?to=${to}`) });
  const move = useMutation({
    mutationFn: () => api<{ changed: number; stay_total: number }>('POST', path, { to }),
    onSuccess: (r) => {
      const name = others.find((x) => x.id === to)?.name ?? '';
      toast(r.stay_total > 0 ? t('admin.srv_move_done_stay', { n: r.changed, name, stay: r.stay_total }) : t('admin.srv_move_done', { n: r.changed, name }));
      void qc.invalidateQueries({ queryKey: ENGINE_KEY });
      void qc.invalidateQueries({ queryKey: ['engine-plans'] });
      void qc.invalidateQueries({ queryKey: ['engine-move-channels'] });
      onClose();
    },
    // all or nothing: after a refusal the list is read again
    onError: (e) => { toast((e as Error).message, 'error'); void q.refetch(); },
  });
  const p = q.data;
  const names = (list: Moved[], total: number, why: boolean) => (
    <>
      <ul className="max-h-[30vh] divide-y divide-border overflow-y-auto rounded-md border border-border">
        {list.map((c) => (
          <li key={c.id} className={why ? 'flex flex-col gap-0.5 px-3 py-1.5 text-[13px] sm:flex-row sm:items-center sm:gap-3' : 'flex items-center gap-3 px-3 py-1.5 text-[13px]'}>
            <span className={why ? 'min-w-0 text-text sm:w-2/5 sm:shrink-0 sm:truncate' : 'min-w-0 flex-1 truncate text-text'}>{c.name || `#${c.id}`}</span>
            {why && c.why && <span className="min-w-0 flex-1 text-xs text-muted">{t(`admin.srv_move_why_${c.why}`)}</span>}
          </li>
        ))}
      </ul>
      {list.length < total && <p className="mt-2 text-xs text-muted">{t('admin.tool_preview_more', { n: total - list.length })}</p>}
    </>
  );
  return (
    <Modal open onClose={onClose} onSubmit={() => move.mutate()} title={t('admin.srv_move_modal', { name: s.name })} description={t('admin.srv_move_modal_desc')} width={640}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" icon={<ArrowRightLeft />} loading={move.isPending} disabled={!p || p.total === 0}>{t('admin.srv_move_go', { n: p?.total ?? 0 })}</Button>
      </>}>
      <div className="space-y-4">
        <Field label={t('admin.srv_move_to')}>
          {(id) => (
            <Select id={id} value={to} onChange={(e) => setTo(Number(e.target.value))}>
              <option value={0}>{t('admin.srv_move_pick')}</option>
              {others.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            </Select>
          )}
        </Field>
        {to > 0 && q.isLoading && <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-7" />)}</div>}
        {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
        {p && p.total === 0 && p.stay_total === 0 && <p className="text-sm text-muted">{t('admin.srv_move_none')}</p>}
        {p && p.total > 0 && p.to_offline && <Alert tone="warning">{t('admin.srv_move_offline')}</Alert>}
        {p && p.archives > 0 && (
          <Alert tone="warning">
            {t('admin.srv_move_archives', { n: p.archives })}
            {p.delays > 0 && <> {t('admin.srv_move_delays', { n: p.delays })}</>}
          </Alert>
        )}
        {p && p.encoders > 0 && <Alert tone="warning">{t('admin.srv_move_encoders', { n: p.encoders })}</Alert>}
        {p && p.total > 0 && (
          <div>
            <p className="mb-2 text-[13px] text-text-2">{t('admin.srv_move_list', { n: p.total })}</p>
            {names(p.move, p.total, false)}
          </div>
        )}
        {p && p.stay_total > 0 && (
          <div>
            <p className="mb-2 text-[13px] text-text-2">{t('admin.srv_move_stay', { n: p.stay_total })}</p>
            {names(p.stay, p.stay_total, true)}
          </div>
        )}
      </div>
    </Modal>
  );
}
