import { useState } from 'react';
import { Film } from 'lucide-react';
import type { VODItem } from '../../lib/types';
import { cn } from '../../components/ui';

export const resLabel = (r: number) => (r >= 2160 ? '4K' : r >= 1080 ? '1080p' : r >= 720 ? '720p' : r > 0 ? 'SD' : '');

export function Poster({ item, className }: { item: Pick<VODItem, 'poster' | 'title'>; className?: string }) {
  const [broken, setBroken] = useState(false);
  return (
    <div className={cn('relative aspect-[2/3] overflow-hidden rounded-md bg-surface-3', className)}>
      {item.poster && !broken
        ? <img src={item.poster} alt="" loading="lazy" onError={() => setBroken(true)} className="size-full object-cover" />
        : <div className="flex size-full flex-col items-center justify-center gap-2 p-3 text-center text-muted"><Film className="size-6" /><span className="line-clamp-3 text-xs">{item.title}</span></div>}
    </div>
  );
}
