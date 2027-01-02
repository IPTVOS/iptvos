import { useState } from 'react';
import { Cast, Eye, KeyRound, SlidersHorizontal } from 'lucide-react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { fmtKbps, fmtRelative } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, Field, FormModal, Input, Switch, Textarea, useConfirm, useToast } from '../components/ui';

// A channel whose source is the operator's own encoder (streamlink/ingest.go):
// where the encoder sends to, what it must show, and what the stream server
// sees of it. Saved at once, like the channel's other parts that act on a
// running channel.

type State = 'receiving' | 'waiting' | 'no_server' | 'offline' | 'update_agent' | 'port' | 'secret';
interface Refusal { at: string; addr: string; proto: string; why: 'key' | 'passphrase' | 'address' | 'busy' | 'stream' }
interface Ingest {
  protocol: 'srt' | 'rtmp'; server_id: number; server_name: string; host: string; port: number;
  state: State; error: string; since: string | null; addr: string; bps: number;
  tracks: { video?: { codec: string; width?: number; height?: number }; audio?: { codec: string }[] } | null;
  rtt_ms: number; lost: number; dropped: number; refused: Refusal | null; server_refused: Refusal | null;
  encrypted: boolean; latency_ms: number; allow: string[]; key_at: string;
  key?: string; passphrase?: string;
}

/** Whether a channel's main source is an own encoder, and over which protocol. */
export const ingestProtocol = (source: string): 'srt' | 'rtmp' | null => (source === 'ingest:srt' ? 'srt' : source === 'ingest:rtmp' ? 'rtmp' : null);

const TONE: Record<State, 'success' | 'neutral' | 'warning' | 'danger'> = { receiving: 'success', waiting: 'neutral', no_server: 'warning', offline: 'warning', update_agent: 'warning', port: 'danger', secret: 'danger' };
const codec = (c: string) => ({ h264: 'H.264', hevc: 'HEVC', aac: 'AAC' } as Record<string, string>)[c] ?? c.toUpperCase();
const host = (h: string) => (h.includes(':') ? `[${h}]` : h);

/** The card in the channel editor, under the sources. */
export function ChannelIngest({ streamId, disabled }: { streamId: number; disabled?: boolean }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const path = `/api/admin/engine/channels/${streamId}/ingest`;
  const key = ['engine-channel-ingest', streamId];
  const q = useQuery({ queryKey: key, retry: false, refetchInterval: 5_000, queryFn: () => api<Ingest>('GET', path) });
  // the key and the passphrase come only when asked for, and stay here
  const [secrets, setSecrets] = useState<{ key: string; passphrase: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const [settings, setSettings] = useState(false);
  const g = q.data;
  if (!g) return null; // loading, or the servers may not be seen
  const took = (a: Ingest) => { qc.setQueryData(key, { ...a, key: undefined, passphrase: undefined }); setSecrets({ key: a.key ?? '', passphrase: a.passphrase ?? '' }); };
  const ask = async (method: 'POST', sub: string) => {
    setBusy(true);
    try { took(await api<Ingest>(method, path + sub)); } catch (e) { toast((e as Error).message, 'error'); } finally { setBusy(false); }
  };
  const newKey = async () => {
    if (await confirm({ title: t('admin.ingest_new_key_title'), description: t('admin.ingest_new_key_desc'), confirmLabel: t('admin.ingest_new_key'), cancelLabel: t('admin.cancel'), danger: true })) await ask('POST', '/new-key');
  };
  const srt = g.protocol === 'srt';
  const address = g.host && g.port ? (srt ? `srt://${host(g.host)}:${g.port}` : `rtmp://${host(g.host)}:${g.port}/live`) : '';
  const full = !secrets || !address ? '' : srt
    ? `${address}?streamid=${secrets.key}${secrets.passphrase ? `&passphrase=${secrets.passphrase}` : ''}${g.latency_ms ? `&latency=${g.latency_ms * 1000}` : ''}`
    : `${address}/${secrets.key}`;
  const v = g.tracks?.video;
  const facts = g.state !== 'receiving' ? [] : [
    g.since && t('admin.ingest_since', { when: fmtRelative(g.since, lang) }),
    g.addr && t('admin.ingest_from', { addr: g.addr }),
    v && [codec(v.codec), ...(g.tracks?.audio ?? []).map((a) => codec(a.codec))].join(' + '),
    v?.height ? `${v.width}×${v.height}` : '',
    g.bps > 0 && fmtKbps(g.bps / 1000),
    srt && t('admin.ingest_rtt', { ms: g.rtt_ms }),
    srt && g.lost > 0 && t('admin.ingest_lost', { lost: g.lost, dropped: g.dropped }),
  ].filter(Boolean);
  const refusal = (r: Refusal | null, textKey: string) => r && (
    <p className="text-xs text-muted">{t(textKey, { when: fmtRelative(r.at, lang), addr: r.addr, why: t(`admin.ingest_why_${r.why}`) })}</p>
  );
  return (
    <Card className="mt-4">
      <CardHeader icon={<Cast />} title={t('admin.ingest_title')} description={t('admin.ingest_hint')}
        actions={<Badge tone={TONE[g.state]} dot pulse={g.state === 'receiving'}>{t(`admin.ingest_state_${g.state}`)}</Badge>} />
      <CardBody className="space-y-4">
        {g.state === 'no_server' && <Alert tone="warning">{t('admin.ingest_no_server')}</Alert>}
        {g.state === 'offline' && <Alert tone="warning">{t('admin.ingest_offline', { server: g.server_name })}</Alert>}
        {g.state === 'update_agent' && <Alert tone="warning">{t('admin.ingest_update_agent', { server: g.server_name })}</Alert>}
        {g.state === 'port' && <Alert tone="danger">{t('admin.ingest_port', { server: g.server_name, port: g.port, error: g.error })}</Alert>}
        {g.state === 'secret' && <Alert tone="danger">{t('admin.ingest_secret')}</Alert>}
        {facts.length > 0 && <p className="text-[13px] text-text-2 tabular">{facts.join(' · ')}</p>}
        {address && (
          <>
            <p className="text-[13px] text-text-2">{t('admin.ingest_where', { server: g.server_name, port: g.port, transport: srt ? 'UDP' : 'TCP' })}</p>
            <div className="grid gap-4 sm:grid-cols-2">
              <CopyField label={t(srt ? 'admin.ingest_address' : 'admin.ingest_rtmp_server')} value={address} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
              {secrets && <CopyField secret label={t(srt ? 'admin.ingest_streamid' : 'admin.ingest_key')} value={secrets.key} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />}
              {secrets?.passphrase && <CopyField secret label={t('admin.ingest_passphrase')} value={secrets.passphrase} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />}
              {full && <CopyField secret label={t('admin.ingest_full')} value={full} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />}
            </div>
          </>
        )}
        {!disabled && (
          <div className="flex flex-wrap items-center gap-2">
            {!secrets && g.state !== 'secret' && <Button size="sm" icon={<Eye />} loading={busy} onClick={() => ask('POST', '/secrets')}>{t('admin.ingest_show')}</Button>}
            <Button size="sm" icon={<KeyRound />} disabled={busy} onClick={newKey}>{t('admin.ingest_new_key')}</Button>
            <Button size="sm" icon={<SlidersHorizontal />} disabled={busy} onClick={() => setSettings(true)}>{t('admin.ingest_settings')}</Button>
          </div>
        )}
        <p className="text-xs text-muted">{t(srt ? 'admin.ingest_note_srt' : 'admin.ingest_note_rtmp')}</p>
        {g.state === 'waiting' && (
          <p className="text-xs text-muted">{t('admin.ingest_firewall', { server: g.server_name, port: g.port, transport: srt ? 'UDP' : 'TCP' })} <code className="inline-block font-mono text-xs text-text-2 select-all">sudo iptvos firewall encoders on</code></p>
        )}
        {refusal(g.refused, 'admin.ingest_refused')}
        {refusal(g.server_refused, 'admin.ingest_refused_server')}
      </CardBody>
      {settings && <SettingsModal g={g} path={path} onClose={() => setSettings(false)} onSaved={took} />}
    </Card>
  );
}

function SettingsModal({ g, path, onClose, onSaved }: { g: Ingest; path: string; onClose: () => void; onSaved: (a: Ingest) => void }) {
  const { t } = useI18n();
  const [encrypted, setEncrypted] = useState(g.encrypted);
  const [latency, setLatency] = useState(g.latency_ms ? String(g.latency_ms) : '');
  const [allow, setAllow] = useState(g.allow.join('\n'));
  const srt = g.protocol === 'srt';
  const ms = Number(latency || 0);
  return (
    <FormModal onClose={onClose} width={520} title={t('admin.ingest_settings')} description={t('admin.ingest_settings_desc')} submitDisabled={!Number.isInteger(ms) || ms < 0 || ms > 8000}
      onSubmit={async () => {
        onSaved(await api<Ingest>('PUT', path, { encrypted: srt && encrypted, latency_ms: srt ? ms : 0, allow: allow.split(/[\s,]+/).filter(Boolean) }));
        onClose();
      }}>
      {srt && <Switch checked={encrypted} onChange={setEncrypted} label={t('admin.ingest_encrypt')} description={t('admin.ingest_encrypt_hint')} />}
      {srt && (
        <Field label={t('admin.ingest_latency')} hint={t('admin.ingest_latency_hint')}>
          {(id) => <Input id={id} type="number" min={0} max={8000} step={10} inputMode="numeric" value={latency} placeholder="120" className="tabular" onChange={(e) => setLatency(e.target.value)} />}
        </Field>
      )}
      <Field label={t('admin.ingest_allow')} hint={t('admin.ingest_allow_hint')}>
        {(id) => <Textarea id={id} rows={3} value={allow} spellCheck={false} placeholder="203.0.113.7" className="font-mono text-[13px]" onChange={(e) => setAllow(e.target.value)} />}
      </Field>
    </FormModal>
  );
}
