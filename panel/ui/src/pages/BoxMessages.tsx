import { useState } from 'react';
import { Link } from 'react-router';
import { CirclePause, CirclePlay, MonitorCog, Radio } from 'lucide-react';
import type { User } from '../lib/types';
import { useI18n } from '../lib/i18n';
import { dateTime } from '../lib/format';
import { searchBoxChannels, useBoxCommands, useBoxMessages, useBulk, useCancelBoxCommand, useSendBoxCommand, useSendBoxMessage, type BoxChannel, type BoxCommand, type BoxMessage } from '../lib/queries';
import { Alert, Badge, Button, ComboBox, EmptyState, Field, Modal, Select, Skeleton, Textarea, buttonClass, useConfirm, useToast, type Tone } from '../components/ui';

export const BOX_MESSAGE_MAX = 500;
const WAIT_DAYS = [1, 3, 7, 14, 30];
export const WAIT_DEFAULT = 7;

const TONES: Record<BoxMessage['state'], Tone> = { pending: 'info', delivered: 'success', expired: 'neutral' };
const COMMAND_TONES: Record<BoxCommand['state'], Tone> = { waiting: 'info', sent: 'info', confirmed: 'success', offline: 'neutral', too_old: 'warning', gone: 'warning', cancelled: 'neutral' };

/** What a box can be sent: a message for its screen, or a command. */
export type BoxAction = 'message' | BoxCommand['kind'];
export const BOX_ACTIONS: BoxAction[] = ['message', 'reload', 'restart', 'channel'];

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

/** The choice of what to send, what it does and where it works; for a channel, which one (of the line `channelsOf`). */
export function BoxActionFields({ action, onAction, channelsOf, channel, onChannel }: {
  action: BoxAction; onAction: (v: BoxAction) => void; channelsOf: number; channel: BoxChannel | null; onChannel: (c: BoxChannel | null) => void;
}) {
  const { t } = useI18n();
  return (
    <>
      <Field label={t('admin.box_action')} hint={t(`admin.box_action_${action}_hint`)}>
        {(id) => <Select id={id} value={action} onChange={(e) => onAction(e.target.value as BoxAction)}>
          {BOX_ACTIONS.map((a) => <option key={a} value={a}>{t(`admin.box_action_${a}`)}</option>)}
        </Select>}
      </Field>
      {action === 'channel' && (
        <Field label={t('admin.box_channel')} required hint={t('admin.box_channel_hint')}>
          {(id) => (
            <ComboBox<BoxChannel> id={id} value={channel} onChange={onChannel} search={searchBoxChannels(channelsOf)} minChars={1}
              getKey={(c) => c.id} getLabel={(c) => c.name} placeholder={t('admin.box_channel_ph')} minCharsLabel={t('admin.tk_channel_min', { n: 1 })}
              emptyLabel={t('admin.box_channel_none')} loadingLabel={t('admin.tk_channel_searching')} errorLabel={t('admin.tk_channel_failed')} clearLabel={t('admin.box_channel_clear')} />
          )}
        </Field>
      )}
    </>
  );
}

/** One line of the history: a message or a command, newest first. */
type Sent = { at: string; message?: BoxMessage; command?: BoxCommand };

/** What became of a command, with the time it happened. */
function commandFate(c: BoxCommand, t: (k: string, v?: Record<string, string | number>) => string) {
  switch (c.state) {
    case 'waiting': return t(new Date(c.not_before) > new Date() ? 'admin.box_fate_turn' : 'admin.box_message_until', { time: dateTime(new Date(c.not_before) > new Date() ? c.not_before : c.expires_at) });
    case 'sent': return t(c.taken_by === 'events' ? 'admin.box_fate_events' : 'admin.box_fate_portal', { time: dateTime(c.taken_at!) });
    case 'confirmed': return t('admin.box_fate_done', { time: dateTime(c.done_at!) });
    case 'offline': return t('admin.box_fate_offline', { time: dateTime(c.expires_at) });
    case 'gone': return t('admin.box_fate_gone', { time: dateTime(c.done_at!) });
    case 'cancelled': return t('admin.box_fate_cancelled', { time: dateTime(c.cancelled_at!) });
    default: return c.done_at ? t('admin.box_fate_cannot', { time: dateTime(c.done_at) }) : t('admin.box_fate_old', { time: dateTime(c.old_at!) });
  }
}

/** Everything the panel can do with the set-top box of a line: a message, the commands, the line's own lock, and what became of what was sent. */
export function BoxActionsModal({ line, canLock, onClose }: { line: User; canLock?: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const messages = useBoxMessages(line.id);
  const commands = useBoxCommands(line.id);
  const sendMessage = useSendBoxMessage();
  const sendCommand = useSendBoxCommand();
  const cancelCommand = useCancelBoxCommand();
  const bulk = useBulk('lines');
  const [action, setAction] = useState<BoxAction>('message');
  const [text, setText] = useState('');
  const [days, setDays] = useState(WAIT_DEFAULT);
  const [channel, setChannel] = useState<BoxChannel | null>(null);
  const [status, setStatus] = useState(line.status);
  const [error, setError] = useState('');
  const busy = sendMessage.isPending || sendCommand.isPending;
  const ready = action === 'message' ? !!text.trim() : action !== 'channel' || !!channel;
  const submit = async () => {
    setError('');
    try {
      if (action === 'message') {
        await sendMessage.mutateAsync({ id: line.id, text, days });
        setText('');
        toast(t('admin.box_message_sent'));
        return;
      }
      if (action === 'restart' && !(await confirm({ title: t('admin.box_restart_title', { name: line.username }), description: t('admin.box_restart_desc'),
        confirmLabel: t('admin.box_action_restart'), cancelLabel: t('admin.cancel') }))) return;
      const r = await sendCommand.mutateAsync({ id: line.id, kind: action, stream_id: channel?.id });
      toast(t(r.online ? 'admin.box_command_queued' : 'admin.box_command_queued_off'));
    } catch (e) { setError((e as Error).message); }
  };
  const withdraw = (c: BoxCommand) => cancelCommand.mutateAsync({ line: line.id, id: c.id })
    .then(() => toast(t('admin.box_command_withdrawn')), (e) => toast((e as Error).message, 'error'));
  const lock = async (on: boolean) => {
    if (!on && !(await confirm({ title: t('admin.line_deactivate_title', { name: line.username }), description: t('admin.line_deactivate_desc'),
      confirmLabel: t('admin.bulk_deactivate'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    try {
      const res = await bulk.mutateAsync({ ids: [line.id], action: on ? 'enable' : 'disable' });
      if (res.failed.length > 0) { toast(res.failed[0].message, 'error'); return; }
      setStatus(on ? 'active' : 'disabled');
      toast(t(on ? 'admin.line_activated' : 'admin.line_deactivated', { name: line.username }));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  const sent: Sent[] = [...(messages.data ?? []).map((m) => ({ at: m.created_at, message: m })), ...(commands.data?.commands ?? []).map((c) => ({ at: c.created_at, command: c }))]
    .sort((a, b) => b.at.localeCompare(a.at));
  const loaded = messages.data && commands.data;
  return (
    <Modal open onClose={onClose} onSubmit={() => { if (ready && !busy) void submit(); }} width={560} title={`${t('admin.box_actions')}: ${line.username}`} description={t('admin.box_actions_sub')}
      footer={<><Button onClick={onClose}>{t('admin.close')}</Button><Button type="submit" variant="primary" loading={busy} disabled={!ready}>{t('admin.box_message_send')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {commands.data && <div><Badge tone={commands.data.online ? 'success' : 'neutral'} dot>{t(commands.data.online ? 'admin.box_online' : 'admin.box_offline')}</Badge></div>}
      {commands.data?.mode === 'events' && <Alert tone="info">{t('admin.box_mode_events')}</Alert>}
      <BoxActionFields action={action} onAction={setAction} channelsOf={line.id} channel={channel} onChannel={setChannel} />
      {action === 'message' && <BoxMessageFields text={text} days={days} onText={setText} onDays={setDays} />}
      <section className="space-y-3 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.box_line')}</h3>
        <p className="text-[13px] text-muted">{t('admin.box_line_hint')}</p>
        <div className="flex flex-wrap gap-2">
          {canLock && status === 'active' && <Button size="sm" icon={<CirclePause />} loading={bulk.isPending} onClick={() => { void lock(false); }}>{t('admin.bulk_deactivate')}</Button>}
          {canLock && status === 'disabled' && <Button size="sm" icon={<CirclePlay />} loading={bulk.isPending} onClick={() => { void lock(true); }}>{t('admin.bulk_activate')}</Button>}
          <Link to={`/connections?q=${encodeURIComponent(line.username)}`} className={buttonClass({ size: 'sm' })}><Radio className="mr-1.5" />{t('admin.nav_connections')}</Link>
        </div>
      </section>
      <section className="space-y-3 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.box_sent')}</h3>
        {messages.isError && <Alert tone="danger">{messages.error.message}</Alert>}
        {commands.isError && <Alert tone="danger">{commands.error.message}</Alert>}
        {!loaded && !messages.isError && !commands.isError && <Skeleton className="h-16" />}
        {loaded && sent.length === 0 && <EmptyState icon={<MonitorCog />} title={t('admin.box_sent_empty')} />}
        {sent.length > 0 && (
          <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
            {sent.map(({ message: m, command: c }) => m ? (
              <li key={`m${m.id}`} className="flex items-start gap-3 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="break-words whitespace-pre-wrap text-text">{m.text}</div>
                  <div className="text-xs text-muted">
                    {m.sent_by ? t('admin.box_message_by', { time: dateTime(m.created_at), name: m.sent_by }) : dateTime(m.created_at)}
                    {' · '}{m.state === 'delivered' ? t('admin.box_message_at', { time: dateTime(m.delivered_at!) }) : t(m.state === 'pending' ? 'admin.box_message_until' : 'admin.box_message_ended', { time: dateTime(m.expires_at) })}
                  </div>
                </div>
                <Badge tone={TONES[m.state]} dot>{t(`admin.box_state_${m.state}`)}</Badge>
              </li>
            ) : c && (
              <li key={`c${c.id}`} className="flex items-start gap-3 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="break-words font-medium text-text">{t(`admin.box_action_${c.kind}`)}{c.kind === 'channel' && c.label ? `: ${c.label}` : ''}</div>
                  <div className="text-xs text-muted">
                    {c.sent_by ? t('admin.box_message_by', { time: dateTime(c.created_at), name: c.sent_by }) : dateTime(c.created_at)}
                    {' · '}{commandFate(c, t)}
                  </div>
                </div>
                <div className="flex shrink-0 flex-col items-end gap-1.5">
                  <Badge tone={COMMAND_TONES[c.state]} dot>{t(`admin.box_command_${c.state}`)}</Badge>
                  {c.state === 'waiting' && <Button size="sm" variant="ghost" loading={cancelCommand.isPending && cancelCommand.variables?.id === c.id} onClick={() => { void withdraw(c); }}>{t('admin.box_command_withdraw')}</Button>}
                </div>
              </li>
            ))}
          </ul>
        )}
        <p className="text-[13px] text-muted">{t('admin.box_sent_note')}</p>
      </section>
    </Modal>
  );
}
