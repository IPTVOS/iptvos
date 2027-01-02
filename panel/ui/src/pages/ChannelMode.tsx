import { useEffect, useId, useMemo, useRef, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { RUN_MODES, type RunMode, type RunState } from '../lib/runMode';
import { KeepTimes } from './ChannelAdvanced';
import { BulkPreview, type Preview } from './BulkAdvanced';
import { Alert, Button, ChoiceCard, Field, Modal, Select, errorMessage } from '../components/ui';

// A live channel's mode: Live, On demand or Stopped. The cards of the editor,
// the choice of the imports and the window for many channels at once.

/** What the live channels do now, by stream id; the idle and the stopped ones are left out. */
export function useRunStates(enabled = true) {
  return useQuery({ queryKey: ['run-states'], queryFn: () => api<{ states: Record<string, { state: RunState; reason?: string }> }>('GET', '/api/admin/streams/run-states'),
    refetchInterval: 5_000, retry: false, enabled });
}

/** The three modes side by side; blocked: modes that cannot be chosen. */
export function ModeCards({ value, onChange, disabled, blocked = [] }: { value: RunMode | ''; onChange: (m: RunMode) => void; disabled?: boolean; blocked?: readonly RunMode[] }) {
  const { t } = useI18n();
  const name = useId();
  return (
    <div role="radiogroup" aria-label={t('admin.rm_title')} className="grid gap-3 sm:grid-cols-3">
      {RUN_MODES.map((m) => (
        <ChoiceCard key={m} name={name} on={value === m} onPick={() => onChange(m)} disabled={disabled || blocked.includes(m)} title={t(`admin.rm_${m}`)}
          sub={<span className="text-xs">{t(`admin.rm_${m}_desc`)}</span>} />
      ))}
    </div>
  );
}

/** The mode new channels of an import get. */
export function ModeSelect({ value, onChange, disabled, hint }: { value: RunMode; onChange: (m: RunMode) => void; disabled?: boolean; hint?: string }) {
  const { t } = useI18n();
  return (
    <Field label={t('admin.rm_new_channels')} hint={hint ?? t(`admin.rm_${value}_desc`)}>
      {(id) => (
        <Select id={id} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value as RunMode)}>
          {RUN_MODES.map((m) => <option key={m} value={m}>{t(`admin.rm_${m}`)}</option>)}
        </Select>
      )}
    </Field>
  );
}

type ModePreview = Preview & { over: { id: number; name: string; live: number; connections: number; wait: number }[] };

/** Set mode: many channels at once. Before it is applied the panel counts them and names the providers with too few connections. */
export function SetModeDialog({ ids, busy, onClose, onApply }: {
  ids: number[]; busy: boolean; onClose: () => void;
  /** sends the change as the bulk action "run_mode" */
  onApply: (extra: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const selected = useRef(ids).current; // the window is modal: the selection of when it opened
  const [mode, setMode] = useState<RunMode | ''>('');
  const [times, setTimes] = useState({ from: '', to: '' });
  const same = mode === 'live' && times.from !== '' && times.from === times.to;
  const body = useMemo(() => ({ run_mode: mode, ...(mode === 'live' && { keep_from: times.from, keep_to: times.to }) }), [mode, times]);
  const [pre, setPre] = useState<ModePreview | null>(null);
  const [error, setError] = useState<string | null>(null);
  useEffect(() => {
    setPre(null);
    setError(null);
    if (!mode || same) return;
    let gone = false;
    const timer = setTimeout(() => {
      api<ModePreview>('POST', '/api/admin/streams/bulk/preview', { ids: selected, action: 'run_mode', ...body })
        .then((p) => { if (!gone) setPre(p); }, (e) => { if (!gone) setError(errorMessage(e)); });
    }, 300);
    return () => { gone = true; clearTimeout(timer); };
  }, [body, mode, same, selected]);
  return (
    <Modal open onClose={onClose} onSubmit={() => { void onApply(body); }} title={t('admin.rm_set')} width={760}
      description={t('admin.bulk_applies_to', { n: selected.length })}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={busy} disabled={!pre || pre.change === 0}>{t('admin.bulk_apply', { n: pre?.change ?? 0 })}</Button></>}>
      <div className="space-y-4">
        <ModeCards value={mode} onChange={setMode} />
        {mode === 'live' && <KeepTimes from={times.from} to={times.to} onChange={(from, to) => setTimes({ from, to })} />}
        {mode && !pre && !error && !same && <p className="text-[13px] text-muted" role="status">{t('admin.bulk_adv_counting')}</p>}
        {error && <Alert tone="danger">{error}</Alert>}
        {pre && pre.over.length > 0 && (
          <Alert tone="warning" title={t('admin.rm_over')}>
            <ul className="max-h-40 space-y-0.5 overflow-y-auto text-[13px]">
              {pre.over.map((p) => <li key={p.id}><span className="font-medium">{p.name}</span>: {t('admin.rm_over_row', { live: p.live, connections: p.connections, wait: p.wait })}</li>)}
            </ul>
          </Alert>
        )}
        {pre && mode === 'stopped' && pre.change > 0 && <Alert tone="warning">{t('admin.bulk_stop_desc')}</Alert>}
        {pre && <BulkPreview pre={pre} total={selected.length} unchanged={t('admin.rm_unchanged', { n: pre.unchanged })} />}
      </div>
    </Modal>
  );
}
