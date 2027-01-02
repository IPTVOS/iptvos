import { useEffect, useState } from 'react';
import type { PlayerCard, XC } from './api';

const FIRST = 8_000; // after a channel starts: zapping through asks for nothing
const EVERY = 60_000;

const PLACE: Record<string, string> = {
  bottom: 'bottom-[6%] left-1/2 -translate-x-1/2',
  top: 'top-[6%] left-1/2 -translate-x-1/2',
  center: 'top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2',
  'top-left': 'top-[6%] left-[4%]',
  'top-right': 'top-[6%] right-[4%]',
  'bottom-left': 'bottom-[6%] left-[4%]',
  'bottom-right': 'bottom-[6%] right-[4%]',
};

/** The card the panel has for this line over the live channel it plays: asked for a moment after the
 * channel starts and then once a minute, shown for its seconds. Playback is not touched. */
export function useCard(xc: XC, channel: number | null): PlayerCard | null {
  const [card, setCard] = useState<PlayerCard | null>(null);
  useEffect(() => {
    setCard(null);
    if (channel == null) return;
    let gone = false;
    let hide: ReturnType<typeof setTimeout> | undefined;
    const ask = () => {
      if (document.hidden) return; // nobody looks: the card waits
      xc.cards(channel).then((r) => {
        if (gone || !r?.card) return;
        setCard(r.card);
        clearTimeout(hide);
        hide = setTimeout(() => setCard(null), Math.min(Math.max(r.card.seconds, 5), 30) * 1000);
      }).catch(() => {});
    };
    const first = setTimeout(ask, FIRST);
    const every = setInterval(ask, EVERY);
    return () => { gone = true; clearTimeout(first); clearInterval(every); clearTimeout(hide); };
  }, [xc, channel]);
  return card;
}

export function CardOverlay({ card }: { card: PlayerCard }) {
  return (
    <div role="status" className={`pointer-events-none absolute z-10 w-[62%] max-w-[92%] rounded-lg bg-black/85 px-4 py-3 text-center text-white ${PLACE[card.position] ?? PLACE.bottom}`}>
      <div className="whitespace-pre-line text-sm font-semibold sm:text-base">{card.text}</div>
      {card.address && <div className="mt-1 break-all text-xs text-white/80 sm:text-sm">{card.address}</div>}
    </div>
  );
}
