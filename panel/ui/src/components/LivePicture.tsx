import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Tv } from 'lucide-react';
import { api } from '../lib/api';
import { fmtRelative } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { pictureURL, shortAge, type LivePictures } from '../lib/livePictures';
import { cn } from './ui';

// Live pictures: a small still picture of a running channel, made by its stream server about every 45 seconds.
// The box is 16:9 and keeps its size with and without a picture, so a list never moves (docs/design.md › Tables).

/** The channels' newest pictures (which, and how old); `on` is undefined until the panel answered. */
export function useLivePictures(enabled: boolean) {
  const q = useQuery({ queryKey: ['live-pictures'], enabled, refetchInterval: 15_000, queryFn: () => api<LivePictures>('GET', '/api/admin/streams/pictures') });
  return { on: q.data?.on, pictures: q.data?.pictures };
}

/**
 * Whether a table has room for the picture column (tables are cut at the card's edge, so a column too many would
 * push others out of sight). It is tried once for each width and `layout` (what else changes the columns) and steps
 * back, before the browser paints, as soon as the table is wider than its card; it does not come and go with the
 * live values.
 */
export function useRoomForPictures(layout: string) {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(0);
  const [full, setFull] = useState('');
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  const key = `${width}|${layout}`;
  useLayoutEffect(() => {
    const table = box.current?.querySelector('table');
    if (width > 0 && table && table.offsetWidth > width) setFull(key);
  }); // after every render: the values come in one after the other
  return { box, room: full !== key };
}

type Shot = LivePictures['pictures'][string] | undefined;

/** The 16:9 box: the picture, or a neutral placeholder. `className` gives its width. */
function PictureBox({ id, shot, className, title, iconClassName }: { id: number; shot: Shot; className: string; title: string; iconClassName: string }) {
  const [broken, setBroken] = useState(0); // the picture that could not be loaded (it was dropped meanwhile)
  return (
    <span className={cn('flex aspect-video shrink-0 items-center justify-center overflow-hidden rounded-md bg-surface-3 text-muted', className)} title={title}>
      {shot && broken !== shot.v
        // the browser shows the last picture until the next one is there
        ? <img src={pictureURL(id, shot.v)} alt={title} decoding="async" loading="lazy" onError={() => setBroken(shot.v)} className="size-full object-contain" />
        : <Tv className={iconClassName} role="img" aria-label={title} />}
    </span>
  );
}

function useTitle(shot: Shot, adult: boolean) {
  const { t, lang } = useI18n();
  if (shot) return t('admin.pic_title', { age: fmtRelative(new Date(Date.now() - shot.age * 1000).toISOString(), lang) });
  return t(adult ? 'admin.pic_adult' : 'admin.pic_none');
}

/** In the logo's place, where a list has no room for the column: the picture, or else the logo in a box as wide. */
export function LivePictureLogo({ id, shot, adult, logo }: { id: number; shot: Shot; adult: boolean; logo: ReactNode }) {
  const title = useTitle(shot, adult);
  return shot
    ? <PictureBox id={id} shot={shot} title={title} className="w-12" iconClassName="size-3.5" />
    : <span className="flex w-12 shrink-0 justify-center">{logo}</span>;
}

/** A list's cell: the picture (larger on a phone's card) and its age, both in a place of fixed width. */
export function LivePictureCell({ id, shot, adult, phone }: { id: number; shot: Shot; adult: boolean; phone: boolean }) {
  const { t } = useI18n();
  const title = useTitle(shot, adult);
  const age = shot && shortAge(shot.age);
  return (
    <span className="flex items-center gap-1">
      <PictureBox id={id} shot={shot} title={title} className={phone ? 'w-16' : 'w-12'} iconClassName="size-3.5" />
      <span className="w-9 shrink-0 whitespace-nowrap text-2xs text-muted tabular">{age && t(age.key, { n: age.n })}</span>
    </span>
  );
}

/** The editor's picture: as wide as its card, its age below. */
export function LivePictureCard({ id, adult }: { id: number; adult: boolean }) {
  const { on, pictures } = useLivePictures(true);
  const shot = pictures?.[id];
  const title = useTitle(shot, adult);
  if (on === false) return null;
  return (
    <div>
      <PictureBox id={id} shot={shot} title={title} className="w-full" iconClassName="size-6" />
      <p className="mt-1.5 text-xs text-muted tabular">{title}</p>
    </div>
  );
}
