import { useQuery } from '@tanstack/react-query';
import { fixed } from '../../lib/format';
import { Play } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import type { TitlePlace, TitleStream } from '../../lib/types';
import { Alert, Button, Modal, cn } from '../../components/ui';
import { Video } from '../../player/Video';

/** "EN | Action (+2)": a title's first category with the others as a count (all of them on hover). */
export function CategoryLine({ cats, className }: { cats?: TitlePlace[]; className?: string }) {
  const { t } = useI18n();
  if (!cats?.length) return <span className="text-muted">–</span>;
  const all = cats.map((c) => `${c.name || t('admin.tp_catch_all')}${c.auto ? '' : ` (${t('admin.tp_manual')})`}`).join('\n');
  return (
    <span className={cn('block truncate', className)} title={all}>
      <span className={cats[0].auto ? 'text-text' : 'font-medium text-primary'}>{cats[0].name || t('admin.tp_catch_all')}</span>
      {cats.length > 1 && <span className="text-muted"> {t('admin.tp_more', { n: cats.length - 1 })}</span>}
    </span>
  );
}

const codecName: Record<string, string> = { h264: 'H.264', hevc: 'HEVC', av1: 'AV1', vp9: 'VP9', mpeg2: 'MPEG-2', mpeg4: 'MPEG-4', vc1: 'VC-1', x264: 'H.264', x265: 'HEVC' };

/** "HEVC · 6.2 Mbit/s · 2:14 h" and the audio tracks. */
export function streamLine(s?: TitleStream | null): { video: string; audio: string; langs: string; subs: string } {
  if (!s) return { video: '', audio: '', langs: '', subs: '' };
  const v = [codecName[s.codec?.toLowerCase()] ?? s.codec?.toUpperCase(), s.hdr ? 'HDR' : '', s.container?.toUpperCase(),
    s.bitrate > 0 ? `${fixed(s.bitrate / 1000, 1)} Mbit/s` : '',
    s.duration_ms > 0 ? `${Math.floor(s.duration_ms / 3_600_000)}:${String(Math.floor(s.duration_ms / 60_000) % 60).padStart(2, '0')} h` : ''].filter(Boolean);
  return { video: v.join(' · '), audio: s.audio.map((a) => a.toUpperCase()).join(', '),
    langs: (s.languages ?? []).map((l) => l.toUpperCase()).join(' · '), subs: (s.subs ?? []).map((l) => l.toUpperCase()).join(' · ') };
}

/** The audio languages and subtitles of a title's best file (from its headers). */
export function Languages({ s }: { s?: TitleStream | null }) {
  const { t } = useI18n();
  const l = streamLine(s);
  if (!l.langs && !l.subs) return null;
  return (
    <div className="mt-0.5 space-y-0.5 text-[11px] text-muted">
      {l.langs && <div title={l.audio}><span className="font-medium text-text-2">{t('admin.tp_audio')}:</span> {l.langs}</div>}
      {l.subs && <div><span className="font-medium text-text-2">{t('admin.tp_subs')}:</span> {l.subs}</div>}
    </div>
  );
}

/** Watch a movie or an episode in the panel as a viewer gets it: from its stream server, or passed on by the panel. */
export function PlayModal({ itemId, episodeId, fileId, title, onClose }: { itemId: number; episodeId?: number; fileId?: number; title: string; onClose: () => void }) {
  const { t } = useI18n();
  const args = new URLSearchParams({ ...(episodeId ? { episode_id: String(episodeId) } : {}), ...(fileId ? { file_id: String(fileId) } : {}) });
  // the address holds a token of its own: asked once per opening, never from the cache
  const q = useQuery({ queryKey: ['title-preview', itemId, episodeId, fileId], queryFn: () => api<{ url: string; hls: string; server: boolean }>('GET', `/api/admin/vod/items/${itemId}/preview?${args}`),
    retry: false, gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false });
  return (
    <Modal open onClose={onClose} title={title} width={900} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {q.isError ? <Alert tone="danger">{(q.error as Error).message}</Alert>
        : <div className="aspect-video overflow-hidden rounded-md bg-black">
          {q.data && <Video src={{ url: q.data.url, hls: q.data.hls || undefined, live: false, title: '' }} tracks={{ duration: 0, audio: [], subs: [], hls: !!q.data.hls }} />}
        </div>}
      <p className="text-xs text-text-2">{t('admin.preview_file_hint')}</p>
    </Modal>
  );
}

export function PlayButton({ onClick, label }: { onClick: () => void; label: string }) {
  return <Button size="icon-sm" variant="ghost" icon={<Play />} aria-label={label} title={label} onClick={onClick} />;
}
