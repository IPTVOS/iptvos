import { useEffect, useRef, useState } from 'react';
import { Play } from 'lucide-react';
import { useI18n } from '../lib/i18n';

const WAIT = 10; // seconds

/** At the end of an episode, over the picture: the next one plays by itself unless the viewer says no. */
export function NextCard({ title, image, onPlay, onCancel }: { title: string; image?: string; onPlay: () => void; onCancel: () => void }) {
  const { t } = useI18n();
  const [left, setLeft] = useState(WAIT);
  const play = useRef(onPlay);
  play.current = onPlay;
  useEffect(() => {
    const end = Date.now() + WAIT * 1000;
    const id = setInterval(() => {
      const s = Math.ceil((end - Date.now()) / 1000);
      setLeft(Math.max(0, s));
      if (s <= 0) { clearInterval(id); play.current(); }
    }, 250);
    return () => clearInterval(id);
  }, []);
  const first = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    // the browser's own fullscreen shows the video alone: leave it, or nobody sees the card
    if (document.fullscreenElement instanceof HTMLVideoElement) void document.exitFullscreen().catch(() => {});
    for (const v of document.querySelectorAll<HTMLVideoElement & { webkitDisplayingFullscreen?: boolean; webkitExitFullscreen?: () => void }>('video')) {
      if (v.webkitDisplayingFullscreen) v.webkitExitFullscreen?.();
    }
    // somebody may be writing in a dialog, e.g. a problem report
    if (!document.querySelector('[role="dialog"], [role="alertdialog"]')) first.current?.focus();
  }, []);
  const button = 'flex h-9 items-center gap-1.5 rounded-md px-3.5 text-sm font-medium [&_svg]:size-4';
  return (
    <div role="group" aria-label={t('ui.next_episode')} className="absolute inset-0 z-10 flex items-center justify-center bg-black/80 p-4 text-white">
      <div className="flex w-full max-w-md items-center gap-4">
        {image && <img src={image} alt="" className="hidden aspect-video w-36 shrink-0 rounded-md object-cover sm:block" />}
        <div className="min-w-0 flex-1 space-y-3">
          <div>
            <div className="text-xs text-white/70" aria-live="off">{t('ui.next_episode_in', { n: left })}</div>
            <div className="truncate font-semibold">{title}</div>
          </div>
          <div className="flex flex-wrap gap-2">
            <button type="button" ref={first} onClick={onPlay} className={`${button} bg-white text-black hover:bg-white/85`}><Play />{t('ui.play_now')}</button>
            <button type="button" onClick={onCancel} className={`${button} bg-white/15 hover:bg-white/25`}>{t('admin.cancel')}</button>
          </div>
        </div>
      </div>
    </div>
  );
}
