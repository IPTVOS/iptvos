import { useState } from 'react';
import { MessageSquare } from 'lucide-react';
import type { User } from '../lib/types';
import { useI18n } from '../lib/i18n';
import { dateTime } from '../lib/format';
import { useBoxMessages, useSendBoxMessage, type BoxMessage } from '../lib/queries';
import { Alert, Badge, Button, EmptyState, Field, Modal, Select, Skeleton, Textarea, useToast, type Tone } from '../components/ui';

export const BOX_MESSAGE_MAX = 500;
const WAIT_DAYS = [1, 3, 7, 14, 30];
export const WAIT_DEFAULT = 7;

const TONES: Record<BoxMessage['state'], Tone> = { pending: 'info', delivered: 'success', expired: 'neutral' };

/** Text and waiting time of a message, for one line and for a selection. */
export function BoxMessageFields({ text, days, onText, onDays }: { text: string; days: number; onText: (v: string) => void; onDays: (v: number) => void }) {
  const { t } = useI18n();
  return (
    <>
      <Field label={t('admin.box_message_text')} required hint={t('admin.box_message_text_hint', { n: BOX_MESSAGE_MAX - [...text].length })}>
        {(id) => <Textarea id={id} rows={4} value={text} onChange={(e) => onText([...e.target.value].slice(0, BOX_MESSAGE_MAX).join(''))} />}
      </Field>
      <Field label={t('admin.box_message_days')} hint={t('admin.box_message_days_hint')}>
        {(id) => <Select id={id} value={days} onChange={(e) => onDays(Number(e.target.value))}>
          {WAIT_DAYS.map((d) => <option key={d} value={d}>{t(d === 1 ? 'admin.box_message_day_one' : 'admin.box_message_day_n', { n: d })}</option>)}
        </Select>}
      </Field>
    </>
  );
}

/** A message for the screen of a line's set-top box, and what became of the ones before. */
export function BoxMessageModal({ line, onClose }: { line: User; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const list = useBoxMessages(line.id);
  const send = useSendBoxMessage();
  const [text, setText] = useState('');
  const [days, setDays] = useState(WAIT_DEFAULT);
  const submit = async () => {
    try {
      await send.mutateAsync({ id: line.id, text, days });
      setText('');
      toast(t('admin.box_message_sent'));
    } catch { /* the window shows it */ }
  };
  return (
    <Modal open onClose={onClose} onSubmit={() => { if (text.trim() && !send.isPending) void submit(); }} width={560} title={`${t('admin.box_message')}: ${line.username}`} description={t('admin.box_message_sub')}
      footer={<><Button onClick={onClose}>{t('admin.close')}</Button><Button type="submit" variant="primary" loading={send.isPending} disabled={!text.trim()}>{t('admin.box_message_send')}</Button></>}>
      {send.isError && <Alert tone="danger">{send.error.message}</Alert>}
      <BoxMessageFields text={text} days={days} onText={setText} onDays={setDays} />
      <section className="space-y-3 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.box_messages')}</h3>
        {list.isError && <Alert tone="danger">{list.error.message}</Alert>}
        {list.isLoading && <Skeleton className="h-16" />}
        {list.data?.length === 0 && <EmptyState icon={<MessageSquare />} title={t('admin.box_messages_empty')} />}
        {!!list.data?.length && (
          <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
            {list.data.map((m) => (
              <li key={m.id} className="flex items-start gap-3 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="break-words whitespace-pre-wrap text-text">{m.text}</div>
                  <div className="text-xs text-muted">
                    {m.sent_by ? t('admin.box_message_by', { time: dateTime(m.created_at), name: m.sent_by }) : dateTime(m.created_at)}
                    {' · '}{m.state === 'delivered' ? t('admin.box_message_at', { time: dateTime(m.delivered_at!) }) : t(m.state === 'pending' ? 'admin.box_message_until' : 'admin.box_message_ended', { time: dateTime(m.expires_at) })}
                  </div>
                </div>
                <Badge tone={TONES[m.state]} dot>{t(`admin.box_state_${m.state}`)}</Badge>
              </li>
            ))}
          </ul>
        )}
        <p className="text-[13px] text-muted">{t('admin.box_messages_note')}</p>
      </section>
    </Modal>
  );
}
