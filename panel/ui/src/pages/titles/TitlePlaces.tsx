import { useState } from 'react';
import { Play } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import type { TitlePlace, TitleStream } from '../../lib/types';
import { Alert, Button, Modal, cn } from '../../components/ui';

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
    s.bitrate > 0 ? `${(s.bitrate / 1000).toFixed(1)} Mbit/s` : '',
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

/** Watch a movie or an episode in the panel (the panel hands on the file from its server). */
export function PlayModal({ itemId, episodeId, title, onClose }: { itemId: number; episodeId?: number; title: string; onClose: () => void }) {
  const { t } = useI18n();
  const [failed, setFailed] = useState(false);
  const src = `/api/admin/vod/items/${itemId}/play${episodeId ? `?episode_id=${episodeId}` : ''}`;
  return (
    <Modal open onClose={onClose} title={title} width={900} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {failed && <Alert tone="warning">{t('admin.tp_play_failed')}</Alert>}
      <video src={src} controls autoPlay playsInline preload="metadata" onError={() => setFailed(true)} className="aspect-video w-full rounded-md bg-black" />
      <p className="text-xs text-text-2">{t('admin.tp_play_note')}</p>
    </Modal>
  );
}

export function PlayButton({ onClick, label }: { onClick: () => void; label: string }) {
  return <Button size="icon-sm" variant="ghost" icon={<Play />} aria-label={label} title={label} onClick={onClick} />;
}
