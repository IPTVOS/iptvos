import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Megaphone, Pencil, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { dateTime } from '../lib/format';
import { networkName, type StatusNote } from '../lib/reach';
import { fromLocalInput, toLocalInput } from '../lib/statuspage';
import {
  Alert, Card, CardHeader, DataTable, actionsColumn, EmptyState, Field, FormModal, Input, Menu, Select, Textarea, useConfirmAction, type Column,
} from '../components/ui';

// Notes on the public status page for the customers of one network
// (internal/admin/statusnotes.go): written and published by hand, from a
// finding or a row of Monitor › Reach. Nothing publishes one by itself.

const KEY = ['status-notes'];
interface Data { notes: StatusNote[]; enabled: boolean; networks_known: boolean }

/** What a note is about: a network, and the finding it is written from; or a note to change. */
export type NoteSubject = { asn: number; country: string; network: string; finding_id: number | null; note?: StatusNote };

export function StatusNotes({ edit, onEdit, write }: { edit: NoteSubject | null; onEdit: (n: NoteSubject | null) => void; write: boolean }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: KEY, queryFn: () => api<Data>('GET', '/api/admin/status-page/notes'), refetchInterval: 60_000 });
  const ask = useConfirmAction();
  const text = (n: StatusNote) => n.texts[lang] ?? n.texts.en ?? Object.values(n.texts)[0] ?? '';
  const refresh = () => { qc.invalidateQueries({ queryKey: KEY }); };
  const take = (n: StatusNote) => ask({
    title: t('admin.re_note_take'), description: t('admin.re_note_take_desc'), confirmLabel: t('admin.re_note_take'), danger: true, success: t('admin.saved'),
    action: async () => { await api('DELETE', `/api/admin/status-page/notes/${n.id}`); refresh(); },
  });
  const columns: Column<StatusNote>[] = [
    { key: 'net', header: t('admin.re_col_network'), cell: (n) => <span className="font-medium text-text">{networkName(n)}</span> },
    { key: 'text', header: t('admin.re_col_text'), cell: (n) => <span className="block max-w-96 text-[13px] break-words whitespace-normal text-text-2 sm:min-w-56">{text(n)}</span> },
    { key: 'for', header: t('admin.re_note_for'), cell: (n) => t(`admin.re_note_${n.audience}`) },
    { key: 'ends', header: t('admin.re_note_ends'), cell: (n) => <span className="text-[13px] text-text-2">{t(new Date(n.ends_at) > new Date() ? 'admin.re_note_until' : 'admin.re_note_over', { when: dateTime(n.ends_at) })}</span> },
    actionsColumn(t('admin.actions'), (n) => write && <Menu label={t('admin.actions')} items={[
      { label: t('admin.re_note_edit'), icon: <Pencil />, onSelect: () => onEdit({ ...n, note: n }) },
      { label: t('admin.re_note_take'), icon: <Trash2 />, danger: true, onSelect: () => void take(n) },
    ]} />),
  ];
  return (
    <>
      <Card>
        <CardHeader icon={<Megaphone />} title={t('admin.re_notes')} description={t('admin.re_notes_sub')} />
        {q.isError && <Alert tone="danger" className="m-4">{(q.error as Error).message}</Alert>}
        {q.data && !q.data.enabled && q.data.notes.length > 0 && <Alert tone="warning" className="m-4">{t('admin.re_notes_off')}</Alert>}
        <DataTable rows={q.data?.notes} loading={q.isLoading} columns={columns} rowKey={(n) => n.id} pageSize={10}
          empty={<EmptyState icon={<Megaphone />} title={t('admin.re_notes_none')} description={write ? t('admin.re_notes_none_sub') : undefined} />} />
      </Card>
      {edit && q.data && <NoteForm key={edit.note?.id ?? `${edit.asn}|${edit.country}`} of={edit} data={q.data} onClose={() => onEdit(null)} onSaved={refresh} />}
    </>
  );
}

function NoteForm({ of, data, onClose, onSaved }: { of: NoteSubject; data: Data; onClose: () => void; onSaved: () => void }) {
  const { t, lang, supported, languageName } = useI18n();
  const n = of.note;
  const name = networkName(of);
  const draft = useQuery({
    queryKey: ['status-note-draft', name], enabled: !n, staleTime: Infinity,
    queryFn: () => api<{ texts: Record<string, string>; language: string }>('GET', `/api/admin/status-page/notes/draft?network=${encodeURIComponent(name)}`),
  });
  const [texts, setTexts] = useState<Record<string, string>>(n?.texts ?? {});
  useEffect(() => { if (draft.data) setTexts((cur) => ({ ...draft.data.texts, ...cur })); }, [draft.data]);
  const [code, setCode] = useState(lang);
  const [audience, setAudience] = useState<StatusNote['audience']>(n?.audience ?? 'all');
  const [end, setEnd] = useState(toLocalInput(n && new Date(n.ends_at) > new Date() ? n.ends_at : new Date(Date.now() + 24 * 3600_000).toISOString()));
  const submit = async () => {
    const body = { texts, audience, ends_at: fromLocalInput(end), ...(n ? {} : { asn: of.asn, country: of.country, network: of.network, finding_id: of.finding_id }) };
    if (n) await api('PUT', `/api/admin/status-page/notes/${n.id}`, body);
    else await api('POST', '/api/admin/status-page/notes', body);
    onSaved();
    onClose();
  };
  const ready = Object.values(texts).some((s) => s.trim()) && !!fromLocalInput(end);
  return (
    <FormModal title={t('admin.re_note_new', { network: name })} description={t('admin.re_note_desc')} onClose={onClose} onSubmit={submit} width={640}
      submitLabel={n ? t('admin.save') : t('admin.re_note_publish')} submitIcon={n ? undefined : <Megaphone />} submitDisabled={!ready} success={n ? t('admin.saved') : t('admin.re_note_published')}>
      <div className="space-y-4">
        {!data.enabled && <Alert tone="warning" action={<Link to="/settings#status-page" className="font-medium text-primary hover:underline">{t('admin.re_settings')}</Link>}>{t('admin.re_notes_off')}</Alert>}
        <Field label={t('admin.re_note_lang')}>{(id) => (
          <Select id={id} value={code} onChange={(e) => setCode(e.target.value)} className="sm:w-1/2">
            {supported.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}
          </Select>
        )}</Field>
        <Field label={t('admin.re_note_text', { lang: languageName(code) })} hint={t('admin.re_note_text_hint')}>
          {(id) => <Textarea id={id} rows={4} maxLength={500} value={texts[code] ?? ''} onChange={(e) => setTexts((x) => ({ ...x, [code]: e.target.value }))} />}
        </Field>
        <div className="grid items-start gap-4 sm:grid-cols-2">
          <Field label={t('admin.re_note_for')} hint={audience === 'network' ? t(data.networks_known ? 'admin.re_note_network_hint' : 'admin.re_note_no_geo') : undefined}>{(id) => (
            <Select id={id} value={audience} onChange={(e) => setAudience(e.target.value as StatusNote['audience'])}>
              <option value="all">{t('admin.re_note_all')}</option>
              <option value="network">{t('admin.re_note_network')}</option>
            </Select>
          )}</Field>
          <Field label={t('admin.re_note_ends')} hint={t('admin.re_note_ends_hint')}>{(id) => <Input id={id} type="datetime-local" value={end} onChange={(e) => setEnd(e.target.value)} />}</Field>
        </div>
      </div>
    </FormModal>
  );
}
