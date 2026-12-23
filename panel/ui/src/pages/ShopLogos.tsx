import { useDeferredValue, useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, ExternalLink, Image as ImageIcon, Plus, Search, TriangleAlert, X } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { Alert, Button, buttonClass, Card, CardBody, CardHeader, FormBar, Input, Modal, Skeleton, cn, useToast } from '../components/ui';

interface ShopLogo { id: number; name: string; logo: string }
type Place = 'main' | 'restream';
const MAX: Record<Place, number> = { main: 40, restream: 12 };

/** Payments › Shop: which channel logos the plan pages and the restream page show. */
export function ShopLogosCard() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const data = useQuery({ queryKey: ['shop-logos'], queryFn: () => api<Record<Place, ShopLogo[]>>('GET', '/api/admin/shop/logos') });
  const [sel, setSel] = useState<Record<Place, ShopLogo[]>>({ main: [], restream: [] });
  const [dirty, setDirty] = useState(false);
  useEffect(() => { if (data.data) { setSel(data.data); setDirty(false); } }, [data.data]);
  const save = useMutation({
    mutationFn: () => api<Record<Place, ShopLogo[]>>('PUT', '/api/admin/shop/logos', { main: sel.main.map((l) => l.id), restream: sel.restream.map((l) => l.id) }),
    onSuccess: (d) => { qc.setQueryData(['shop-logos'], d); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const set = (p: Place, v: ShopLogo[]) => { setSel((s) => ({ ...s, [p]: v })); setDirty(true); };
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (dirty) save.mutate(); }}>
    <Card>
      <CardHeader icon={<ImageIcon />} accent="teal" title={t('admin.shop_logos')} description={t('admin.shop_logos_sub')}
        actions={<a href="/shop" target="_blank" rel="noopener" className={buttonClass({ size: 'sm' })}><ExternalLink />{t('admin.shop_open')}</a>} />
      <CardBody className="space-y-5">
        {data.isError && <Alert tone="danger">{(data.error as Error).message}</Alert>}
        {data.isLoading && <><Skeleton className="h-28" /><Skeleton className="h-28" /></>}
        {data.data && <>
        <LogoPicker place="main" title={t('admin.shop_logos_main')} hint={t('admin.shop_logos_main_hint')} value={sel.main} onChange={(v) => set('main', v)} disabled={!canWrite} />
        <LogoPicker place="restream" title={t('admin.shop_logos_restream')} hint={t('admin.shop_logos_restream_hint')} value={sel.restream} onChange={(v) => set('restream', v)} disabled={!canWrite} />
        </>}
      </CardBody>
    </Card>
      {canWrite && data.data && (
        <FormBar autoHide dirty={dirty} saving={save.isPending} disabled={!dirty} onDiscard={() => { if (data.data) setSel(data.data); setDirty(false); }} />
      )}
    </form>
  );
}

/** The picked logos as tiles (like in the shop): drag to reorder, × to remove, + to add. */
function LogoPicker({ place, title, hint, value, onChange, disabled }: {
  place: Place; title: string; hint: string; value: ShopLogo[]; onChange: (v: ShopLogo[]) => void; disabled: boolean;
}) {
  const { t } = useI18n();
  const [adding, setAdding] = useState(false);
  const [drag, setDrag] = useState<number | null>(null);
  const [over, setOver] = useState<number | null>(null);
  const move = (from: number, to: number) => {
    if (from === to) return;
    const next = [...value];
    const [x] = next.splice(from, 1);
    next.splice(to, 0, x);
    onChange(next);
  };
  return (
    <section className="space-y-3">
      <div className="flex flex-wrap items-end justify-between gap-2">
        <div>
          <h3 className="text-sm font-semibold text-text">{title} <span className="ml-1 font-normal text-muted tabular">{value.length} / {MAX[place]}</span></h3>
          <p className="text-[13px] text-muted">{hint}</p>
        </div>
        {!disabled && (
          <div className="flex gap-2">
            {value.length > 0 && <Button size="sm" variant="ghost" onClick={() => onChange([])}>{t('admin.shop_logos_clear')}</Button>}
            <Button size="sm" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.shop_logos_add')}</Button>
          </div>
        )}
      </div>
      {value.length === 0 ? (
        <div className="rounded-lg border border-dashed border-border px-4 py-6 text-center text-[13px] text-muted">{t('admin.shop_logos_auto')}</div>
      ) : (
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-5 lg:grid-cols-8">
          {value.map((l, i) => (
            <div key={l.id} draggable={!disabled} title={l.name}
              onDragStart={() => setDrag(i)} onDragEnd={() => { setDrag(null); setOver(null); }}
              onDragOver={(e) => { e.preventDefault(); setOver(i); }}
              onDrop={(e) => { e.preventDefault(); if (drag !== null) move(drag, i); setDrag(null); setOver(null); }}
              className={cn('group relative', !disabled && 'cursor-grab active:cursor-grabbing', drag === i && 'opacity-40')}>
              <LogoTile logo={l} className={cn(over === i && drag !== null && drag !== i && 'ring-2 ring-primary')} />
              <span className="absolute top-1 left-1 rounded bg-black/60 px-1 text-[10px] font-semibold text-white tabular">{i + 1}</span>
              {!disabled && (
                <button type="button" aria-label={t('admin.remove')} onClick={() => onChange(value.filter((x) => x.id !== l.id))}
                  className="absolute -top-1.5 -right-1.5 flex size-5 items-center justify-center rounded-full bg-danger text-white opacity-0 shadow group-hover:opacity-100 focus-visible:opacity-100">
                  <X className="size-3" />
                </button>
              )}
            </div>
          ))}
        </div>
      )}
      {adding && <PickModal title={title} max={MAX[place]} value={value} onClose={() => setAdding(false)} onDone={(v) => { onChange(v); setAdding(false); }} />}
    </section>
  );
}

/** A logo on a dark tile, as the shop shows it; http logos get a warning (blocked on the https shop). */
function LogoTile({ logo, className }: { logo: ShopLogo; className?: string }) {
  const { t } = useI18n();
  const [broken, setBroken] = useState(false);
  const http = logo.logo.startsWith('http://');
  return (
    <div className={cn('relative flex aspect-video items-center justify-center rounded-lg bg-[#0d1220] p-2 ring-1 ring-white/5', className)}>
      {broken ? <span className="truncate px-1 text-[11px] text-white/60">{logo.name}</span>
        : <img src={logo.logo} alt={logo.name} draggable={false} className="max-h-full max-w-full object-contain" onError={() => setBroken(true)} />}
      {(http || broken) && (
        <span title={t(broken ? 'admin.shop_logos_broken' : 'admin.shop_logos_http')} className="absolute right-1 bottom-1 text-warning"><TriangleAlert className="size-3.5" /></span>
      )}
    </div>
  );
}

function PickModal({ title, max, value, onClose, onDone }: { title: string; max: number; value: ShopLogo[]; onClose: () => void; onDone: (v: ShopLogo[]) => void }) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const dq = useDeferredValue(q.trim());
  const [picked, setPicked] = useState<ShopLogo[]>(value);
  const res = useQuery({ queryKey: ['shop-logo-search', dq], queryFn: () => api<ShopLogo[]>('GET', `/api/admin/shop/logos/search?q=${encodeURIComponent(dq)}`) });
  const has = (id: number) => picked.some((p) => p.id === id);
  const toggle = (l: ShopLogo) => setPicked((p) => (has(l.id) ? p.filter((x) => x.id !== l.id) : p.length >= max ? p : [...p, l]));
  return (
    <Modal open onClose={onClose} width={860} title={title} description={t('admin.shop_logos_pick', { n: picked.length, max })}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button variant="primary" onClick={() => onDone(picked)}>{t('admin.shop_logos_take', { n: picked.length })}</Button></>}>
      <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('admin.shop_logos_search')} leading={<Search />} autoFocus />
      <div className="max-h-[55vh] overflow-y-auto pr-1">
        {res.isError && <Alert tone="danger">{(res.error as Error).message}</Alert>}
        {res.isLoading && <Skeleton className="h-40" />}
        {res.data && res.data.length === 0 && <p className="py-10 text-center text-sm text-muted">{t('admin.shop_logos_none')}</p>}
        <div className="grid grid-cols-3 gap-2 sm:grid-cols-5 md:grid-cols-6">
          {(res.data ?? []).map((l) => {
            const on = has(l.id);
            const full = !on && picked.length >= max;
            return (
              <button key={l.id} type="button" onClick={() => toggle(l)} disabled={full} title={l.name} aria-pressed={on}
                className={cn('relative rounded-lg text-left transition', on ? 'ring-2 ring-primary' : 'hover:ring-2 hover:ring-border-strong', full && 'opacity-40')}>
                <LogoTile logo={l} />
                <span className="mt-1 block truncate text-[11px] text-text-2">{l.name}</span>
                {on && <span className="absolute top-1 left-1 flex size-5 items-center justify-center rounded-full bg-primary text-primary-fg"><Check className="size-3" /></span>}
              </button>
            );
          })}
        </div>
      </div>
    </Modal>
  );
}
