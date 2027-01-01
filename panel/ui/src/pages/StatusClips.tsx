import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, CalendarX2, Clapperboard, Globe, Play, RotateCcw, Upload, Users, WifiOff, Wrench } from 'lucide-react';
import type Hls from 'hls.js';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Modal, Skeleton, Switch, cn, useConfirm, useToast } from '../components/ui';

type Kind = 'expired' | 'banned' | 'limit' | 'blocked' | 'offline' | 'maintenance';
interface Clip { kind: Kind; enabled: boolean; custom: boolean; seconds: number; size: number; updated_at?: string }

const ICONS: Record<Kind, ReactNode> = { expired: <CalendarX2 />, banned: <Ban />, limit: <Users />, blocked: <Globe />, offline: <WifiOff />, maintenance: <Wrench /> };

/** Settings › Streaming: the videos players get instead of an error. */
export function StatusClipsCard() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const list = useQuery({ queryKey: ['status-clips'], queryFn: () => api<Clip[]>('GET', '/api/admin/status-clips') });
  const done = (d: Clip[]) => qc.setQueryData(['status-clips'], d);
  const fail = (e: unknown) => toast((e as Error).message, 'error');
  const toggle = useMutation({ mutationFn: (c: Clip) => api<Clip[]>('PUT', `/api/admin/status-clips/${c.kind}`, { enabled: !c.enabled }), onSuccess: done, onError: fail });
  const reset = useMutation({ mutationFn: (k: Kind) => api<Clip[]>('DELETE', `/api/admin/status-clips/${k}`), onSuccess: (d) => { done(d); toast(t('admin.sc_reset_done')); }, onError: fail });
  const upload = useMutation({
    // the file itself as the body (api() sends JSON)
    mutationFn: async ({ k, f }: { k: Kind; f: File }) => {
      const res = await fetch(`/api/admin/status-clips/${k}`, { method: 'POST', credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos', 'Content-Type': 'video/mp2t' }, body: f });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw new ApiError(res.status, body?.error?.code ?? 'error', body?.error?.message ?? res.statusText);
      return body as Clip[];
    },
    onSuccess: (d) => { done(d); toast(t('admin.sc_uploaded')); }, onError: fail,
  });
  const [preview, setPreview] = useState<Clip | null>(null);
  const askReset = async (c: Clip) => {
    if (await confirm({ title: t('admin.sc_reset_title', { name: t(`admin.sc_${c.kind}`) }), description: t('admin.sc_reset_desc'), confirmLabel: t('admin.sc_reset'), cancelLabel: t('admin.cancel'), danger: true })) reset.mutate(c.kind);
  };
  const pick = (k: Kind) => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = '.ts,video/mp2t';
    input.onchange = () => { const f = input.files?.[0]; if (f) upload.mutate({ k, f }); };
    input.click();
  };
  return (
    <Card>
      <CardHeader icon={<Clapperboard />} accent="blue" title={t('admin.sc_title')} description={t('admin.sc_sub')} />
      <CardBody className="space-y-2">
        {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
        {list.isLoading && [0, 1, 2].map((i) => <Skeleton key={i} className="h-16" />)}
        {(list.data ?? []).map((c) => (
          <div key={c.kind} className={cn('flex flex-wrap items-center gap-3 rounded-lg border border-border px-4 py-3', !c.enabled && 'bg-surface-2')}>
            <span className={cn('flex size-9 shrink-0 items-center justify-center rounded-lg [&_svg]:size-4.5', c.enabled ? 'bg-primary-soft text-primary' : 'bg-surface-3 text-muted')}>{ICONS[c.kind]}</span>
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-center gap-2 text-sm font-medium text-text">
                {t(`admin.sc_${c.kind}`)}
                {c.custom ? <Badge tone="info">{t('admin.sc_own')}</Badge> : <Badge>{t('admin.sc_standard')}</Badge>}
              </div>
              <p className="text-[13px] text-muted">
                {t(`admin.sc_${c.kind}_when`)}
                {c.custom && c.updated_at && <> · {t('admin.sc_uploaded_at', { when: fmtRelative(c.updated_at, lang) })}</>}
              </p>
            </div>
            <div className="flex items-center gap-1">
              <Button size="sm" variant="ghost" icon={<Play />} onClick={() => setPreview(c)}>{t('admin.sc_preview')}</Button>
              {canWrite && <Button size="sm" variant="ghost" icon={<Upload />} loading={upload.isPending && upload.variables?.k === c.kind} onClick={() => pick(c.kind)}>{t('admin.sc_upload')}</Button>}
              {canWrite && c.custom && <Button size="sm" variant="ghost" icon={<RotateCcw />} onClick={() => askReset(c)}>{t('admin.sc_reset')}</Button>}
              <Switch checked={c.enabled} disabled={!canWrite || toggle.isPending} onChange={() => toggle.mutate(c)} label={<span className="sr-only">{t(`admin.sc_${c.kind}`)}</span>} />
            </div>
          </div>
        ))}
        <p className="pt-2 text-[13px] text-muted">{t('admin.sc_hint')}</p>
        <pre className="overflow-x-auto rounded-md bg-surface-2 px-3 py-2 font-mono text-[12px] text-text-2">ffmpeg -i clip.mp4 -t 15 -c:v libx264 -bf 0 -g 50 -c:a aac -f mpegts clip.ts</pre>
      </CardBody>
      {preview && <PreviewModal clip={preview} onClose={() => setPreview(null)} />}
    </Card>
  );
}

/** Plays the clip in a loop (hls.js: the browser cannot play MPEG-TS itself). */
function PreviewModal({ clip, onClose }: { clip: Clip; onClose: () => void }) {
  const { t } = useI18n();
  const ref = useRef<HTMLVideoElement>(null);
  useEffect(() => {
    const video = ref.current;
    if (!video) return;
    const seg = `${location.origin}/status-clip/${clip.kind}.ts?v=${encodeURIComponent(clip.updated_at ?? 'std')}`;
    const m3u8 = `#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:${Math.ceil(clip.seconds) + 1}\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:${clip.seconds.toFixed(3)},\n${seg}\n#EXT-X-ENDLIST\n`;
    const url = URL.createObjectURL(new Blob([m3u8], { type: 'application/vnd.apple.mpegurl' }));
    let hls: Hls | null = null;
    let dead = false;
    import('hls.js').then(({ default: H }) => {
      if (dead) return;
      if (H.isSupported()) {
        hls = new H();
        hls.loadSource(url);
        hls.attachMedia(video);
      } else {
        video.src = url; // Safari plays HLS itself
      }
      video.play().catch(() => {});
    });
    return () => { dead = true; hls?.destroy(); URL.revokeObjectURL(url); };
  }, [clip]);
  return (
    <Modal open onClose={onClose} width={760} title={t(`admin.sc_${clip.kind}`)} description={t(`admin.sc_${clip.kind}_when`)}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <video ref={ref} className="aspect-video w-full rounded-lg bg-black" controls muted loop playsInline />
    </Modal>
  );
}
