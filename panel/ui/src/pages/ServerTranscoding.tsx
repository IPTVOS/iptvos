import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Film, Save } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { codecName } from '../lib/transcode';
import type { ChannelTranscode } from '../lib/types';
import { qualityNote } from './ChannelQualities';
import type { EngineServer } from './EngineSettings';
import {
  Alert, Badge, Button, Card, CardBody, CardFooter, CardHeader, Field, KeyValue, KeyValueList, NumberInput, UsageBar, useToast, useToastError,
} from '../components/ui';

// The server page's card "Transcoding" (panel/internal/streamlink/transcoding.go):
// the graphics cards the server's agent found by a test encode, what its
// conversions take now, and the limits that keep them from the channels the
// server only passes on.

interface TranscodeCard {
  kind: 'nvenc' | 'qsv' | 'vaapi'; name?: string; driver?: string; codecs?: string[]; why?: string;
  max_sessions?: number; in_use?: number; sessions?: number; load_pct?: number;
}
interface Converted { id: number; name: string; encoder: ChannelTranscode['encoder']; note?: ChannelTranscode['note']; detail?: string; cpu_pct: number; quality?: number }
interface ServerTranscoding {
  reported: boolean; detected: boolean; cards: TranscodeCard[]; running: number; qualities: number; passed_on: number; cpu_pct: number; cores: number;
  channels: Converted[]; max_channels: number; max_cpu: number; default_cpu: number;
}

/** Who converts, as a badge: the processor, a card, or nobody (passed on as it is), with the reason as its title. */
export function EncoderBadge({ tc }: { tc: Pick<ChannelTranscode, 'encoder' | 'note' | 'detail'> }) {
  const { t } = useI18n();
  const why = tc.note ? t(`admin.tc_note_${tc.note}`) + (tc.detail ? ` (${tc.detail})` : '') : undefined;
  return (
    <span title={why}>
      <Badge tone={tc.encoder === '' ? 'danger' : tc.note ? 'warning' : 'neutral'}>{t(`admin.tc_enc_${tc.encoder || 'none'}`)}</Badge>
    </span>
  );
}

export function TranscodingCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const key = ['engine-server-transcoding', s.id];
  const q = useQuery({ queryKey: key, queryFn: () => api<ServerTranscoding>('GET', `/api/admin/engine/servers/${s.id}/transcoding`), refetchInterval: 5000 });
  const v = q.data;
  const [f, setF] = useState<{ max: number; cpu: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const saved = v ? { max: v.max_channels, cpu: v.max_cpu } : null;
  const savedKey = JSON.stringify(saved);
  // the stored limits show until they are edited here
  const shown = useRef('');
  useEffect(() => {
    if (saved && (f === null || JSON.stringify(f) === shown.current)) setF(saved);
    shown.current = savedKey;
  }, [savedKey]); // eslint-disable-line react-hooks/exhaustive-deps
  const dirty = !!f && !!saved && (f.max !== saved.max || f.cpu !== saved.cpu);
  const valid = !!f && (f.cpu === 0 || f.cpu >= 10);
  const ro = !canWrite || s.status === 'cancelled';
  const save = async () => {
    if (!f) return;
    setBusy(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}/transcoding`, { max_channels: f.max, max_cpu: f.cpu });
      await qc.invalidateQueries({ queryKey: key });
      toast(t('admin.saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  const cpuLimit = v ? v.max_cpu || v.default_cpu : 0;
  return (
    <Card>
      <form onSubmit={(e) => { e.preventDefault(); if (dirty && valid) void save(); }}>
        <CardHeader icon={<Film />} accent="violet" title={t('admin.tc_title')} description={t('admin.tc_srv_desc')} />
        <CardBody className="space-y-5">
          {v && !v.reported && <Alert tone="info">{t(s.connected ? 'admin.tc_srv_old' : 'admin.tc_srv_away')}</Alert>}
          {v?.reported && <>
            <div className="grid items-start gap-x-6 gap-y-4 md:grid-cols-2">
              <div className="space-y-3">
                <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.tc_srv_cards')}</h3>
                {!v.detected && <p className="text-[13px] text-muted">{t('admin.tc_srv_looking')}</p>}
                {v.detected && v.cards.length === 0 && <p className="text-[13px] text-text-2">{t('admin.tc_srv_no_card')}</p>}
                {v.cards.map((c) => (
                  <div key={c.kind} className="space-y-2">
                    <div className="flex flex-wrap items-center gap-2 text-sm">
                      <span className="font-medium">{t(`admin.tc_enc_${c.kind}`)}</span>
                      {c.why ? <Badge tone="warning">{t('admin.tc_srv_unavailable')}</Badge> : (c.codecs ?? []).map((x) => <Badge key={x} tone="success">{codecName(x)}</Badge>)}
                    </div>
                    {c.why && <p className="text-[13px] break-words text-text-2">{t('admin.tc_srv_because', { why: c.why })}</p>}
                    <KeyValueList>
                      {c.name && <KeyValue label={t('admin.tc_srv_card')}>{c.name}</KeyValue>}
                      {c.driver && <KeyValue label={t('admin.tc_srv_driver')}>{c.driver}</KeyValue>}
                      {!c.why && <KeyValue label={t('admin.tc_srv_sessions')}>
                        <span className="tabular-nums">{c.max_sessions ? t('admin.tc_srv_n_of', { n: c.in_use ?? 0, max: c.max_sessions }) : c.in_use ?? 0}
                          {c.sessions != null && c.sessions !== (c.in_use ?? 0) ? ` · ${t('admin.tc_srv_sessions_all', { n: c.sessions })}` : ''}</span>
                      </KeyValue>}
                      {!c.why && c.load_pct != null && <KeyValue label={t('admin.tc_srv_card_load')}><span className="tabular-nums">{c.load_pct} %</span></KeyValue>}
                    </KeyValueList>
                  </div>
                ))}
              </div>
              <div className="space-y-3">
                <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.tc_srv_now')}</h3>
                <UsageBar size="md" label={t('admin.tc_srv_cpu')} value={v.cpu_pct} max={cpuLimit}
                  sub={t('admin.tc_srv_cpu_sub', { pct: v.cpu_pct.toFixed(1), limit: cpuLimit })} />
                <KeyValueList>
                  <KeyValue label={t('admin.tc_srv_running')}><span className="tabular-nums">{v.max_channels && !v.qualities ? t('admin.tc_srv_n_of', { n: v.running, max: v.max_channels }) : v.running}</span></KeyValue>
                  {v.qualities > 0 && <KeyValue label={t('admin.q_srv_running')}><span className="tabular-nums">{v.qualities}</span></KeyValue>}
                  {v.qualities > 0 && v.max_channels > 0 && <KeyValue label={t('admin.q_srv_together')}><span className="tabular-nums">{t('admin.tc_srv_n_of', { n: v.running + v.qualities, max: v.max_channels })}</span></KeyValue>}
                  {v.passed_on > 0 && <KeyValue label={t('admin.tc_srv_passed_on')}><span className="font-semibold tabular-nums text-danger">{v.passed_on}</span></KeyValue>}
                </KeyValueList>
              </div>
            </div>
            {v.passed_on > 0 && <Alert tone="warning">{t('admin.tc_srv_passed_on_hint')}</Alert>}
            {v.channels.length > 0 && (
              <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
                {v.channels.slice(0, 50).map((c) => (
                  <li key={`${c.id}/${c.quality ?? ''}`} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                    <Link to={`/channels/${c.id}`} className="min-w-0 basis-full truncate font-medium hover:underline sm:flex-1 sm:basis-0">{c.name || `#${c.id}`}</Link>
                    {!!c.quality && <span title={t('admin.q_lower')}><Badge tone="info">{`${c.quality}p`}</Badge></span>}
                    <EncoderBadge tc={c} />
                    <span className="ml-auto w-24 text-right tabular-nums text-text-2 sm:ml-0">{c.encoder ? t('admin.tc_cpu_share', { pct: c.cpu_pct.toFixed(1) }) : '–'}</span>
                    {c.note && <p className="basis-full text-xs text-text-2">{t(c.quality ? qualityNote(c.note) : `admin.tc_note_${c.note}`)}{c.detail ? ` (${c.detail})` : ''}</p>}
                  </li>
                ))}
              </ul>
            )}
          </>}
          {f && (
            <div className="grid items-start gap-4 border-t border-border pt-4 md:grid-cols-2">
              <Field label={t('admin.tc_limit_channels')} hint={t('admin.tc_limit_channels_hint')}>
                {(id) => <NumberInput id={id} value={f.max} min={0} max={1000} integer disabled={ro} className="tabular" onChange={(n) => setF({ ...f, max: n })} />}
              </Field>
              <Field label={t('admin.tc_limit_cpu')} hint={t('admin.tc_limit_cpu_hint', { n: v?.default_cpu ?? 80 })} error={valid ? null : t('admin.tc_limit_cpu_bad')}>
                {(id) => <NumberInput id={id} value={f.cpu} min={0} max={100} integer disabled={ro} className="tabular" onChange={(n) => setF({ ...f, cpu: n })}
                  trailing={<span className="text-xs text-muted">%</span>} />}
              </Field>
            </div>
          )}
        </CardBody>
        {!ro && <CardFooter className="flex items-center justify-end gap-2">
          {dirty && <Button type="button" onClick={() => setF(saved)}>{t('ui.discard')}</Button>}
          <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!dirty || !valid}>{t('admin.save')}</Button>
        </CardFooter>}
      </form>
    </Card>
  );
}
