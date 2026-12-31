import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { MessageSquareText, Pencil, Plus, Trash2 } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { useSavedReplies, useTicketMeta, type SavedReply } from '../../lib/tickets';
import { Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, Select, Textarea, useConfirm, useToast } from '../../components/ui';

const PLACEHOLDERS = ['customer_name', 'line_username', 'expiry_date', 'package', 'ticket'];

/** Saved replies: the team's (for the team) and each account's own; placeholders are filled in when used. */
export function SavedRepliesView() {
  const { t } = useI18n();
  const { isStaff, canWrite } = useAuth();
  const list = useSavedReplies();
  const meta = useTicketMeta().data;
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [edit, setEdit] = useState<Partial<SavedReply> | null>(null);
  const mine = (r: SavedReply) => (isStaff ? r.account_id === null : r.account_id !== null);
  const save = useMutation({
    mutationFn: (r: Partial<SavedReply>) => api<SavedReply>(r.id ? 'PUT' : 'POST', `/api/admin/tickets/replies${r.id ? `/${r.id}` : ''}`,
      { title: r.title, body: r.body, category_id: r.category_id ?? null }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-replies'] }); setEdit(null); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/tickets/replies/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['ticket-replies'] }),
    onError: (e) => toast((e as Error).message, 'error'),
  });
  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-3">
        <p className="text-[13px] text-text-2">{t('admin.tk_replies_sub')}</p>
        {canWrite && !edit && <Button variant="primary" icon={<Plus />} onClick={() => setEdit({ title: '', body: '' })}>{t('admin.tk_reply_new')}</Button>}
      </div>
      {edit && (
        <Card>
          <CardHeader title={edit.id ? t('admin.tk_reply_edit') : t('admin.tk_reply_new')} />
          <CardBody className="space-y-3">
            <div className="grid gap-3 sm:grid-cols-[1fr_220px]">
              <Field label={t('admin.tk_reply_title')} required>{(id) => <Input id={id} value={edit.title ?? ''} maxLength={100} onChange={(e) => setEdit({ ...edit, title: e.target.value })} />}</Field>
              <Field label={t('admin.tk_category')}>
                {(id) => (
                  <Select id={id} value={edit.category_id ?? ''} onChange={(e) => setEdit({ ...edit, category_id: Number(e.target.value) || null })}>
                    <option value="">—</option>
                    {(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
                  </Select>
                )}
              </Field>
            </div>
            <Field label={t('admin.tk_reply_text')} required hint={t('admin.tk_reply_placeholders', { list: PLACEHOLDERS.map((p) => `{${p}}`).join(' ') })}>
              {(id) => <Textarea id={id} rows={7} value={edit.body ?? ''} maxLength={10000} onChange={(e) => setEdit({ ...edit, body: e.target.value })} />}
            </Field>
            <div className="flex justify-end gap-2">
              <Button onClick={() => setEdit(null)}>{t('admin.cancel')}</Button>
              <Button variant="primary" loading={save.isPending} disabled={!edit.title?.trim() || !edit.body?.trim()} onClick={() => save.mutate(edit)}>{t('admin.save')}</Button>
            </div>
          </CardBody>
        </Card>
      )}
      {list.data && list.data.length === 0 && !edit && <Card><EmptyState icon={<MessageSquareText />} title={t('admin.tk_replies_empty')} description={t('admin.tk_replies_empty_desc')} /></Card>}
      <div className="grid gap-3 md:grid-cols-2">
        {(list.data ?? []).map((r) => (
          <Card key={r.id}>
            <CardBody className="space-y-2">
              <div className="flex items-center gap-2">
                <span className="min-w-0 flex-1 truncate font-medium text-text">{r.title}</span>
                {!mine(r) && <Badge>{t('admin.tk_reply_team')}</Badge>}
                {mine(r) && canWrite && (
                  <>
                    <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => setEdit(r)} />
                    <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')}
                      onClick={async () => { if (await confirm({ title: t('admin.tk_reply_delete'), description: r.title, confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true })) del.mutate(r.id); }} />
                  </>
                )}
              </div>
              <p className="line-clamp-4 text-[13px] whitespace-pre-wrap text-text-2">{r.body}</p>
            </CardBody>
          </Card>
        ))}
      </div>
    </div>
  );
}
