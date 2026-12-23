import { useEffect, useMemo, useRef, useState } from 'react';
import { geoNaturalEarth1, geoPath, type GeoPermissibleObjects } from 'd3-geo';
import { feature } from 'topojson-client';
import type { GeometryCollection } from 'topojson-specification';
import type { Feature, Geometry } from 'geojson';
import world from 'world-atlas/countries-110m.json';
import { useI18n } from '../lib/i18n';
import { NUMERIC_TO_ALPHA2 } from '../lib/isoNumeric';
import { countryName, flag } from '../lib/countries';
import { Segmented } from '../components/ui';

type Country = Feature<Geometry, { name: string }> & { code: string };

// Country shapes once (Antarctica left out: no viewers, much space).
const COUNTRIES: Country[] = (feature(world, world.objects.countries as GeometryCollection<{ name: string }>).features as Feature<Geometry, { name: string }>[])
  .map((f) => ({ ...f, code: NUMERIC_TO_ALPHA2[String(f.id ?? '')] ?? (f.properties.name === 'Kosovo' ? 'XK' : '') }))
  .filter((f) => f.code !== 'AQ');

/** Fill of a country: one hue, light to dark with the number of viewers (log scale). */
function fill(n: number, max: number): string {
  if (n <= 0) return 'var(--surface-3)';
  const t = max <= 1 ? 1 : Math.log1p(n) / Math.log1p(max);
  return `color-mix(in oklab, var(--primary) ${Math.round(25 + 75 * t)}%, var(--surface))`;
}

/** Live viewers per country on a world map; click a country to filter by it. */
export default function ViewerMap({ counts, noCountry = 0, selected, onSelect }: {
  counts: Map<string, number>; noCountry?: number; selected: string; onSelect: (code: string) => void;
}) {
  const { t, lang } = useI18n();
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(720);
  const [hover, setHover] = useState<{ code: string; x: number; y: number } | null>(null);
  // World or zoomed to the countries with viewers; narrow screens start zoomed.
  const [view, setView] = useState<'world' | 'viewers' | null>(null);

  useEffect(() => {
    const el = box.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(Math.max(280, el.clientWidth)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const max = Math.max(0, ...counts.values());
  const narrow = width < 640;
  const zoom = (view ?? (narrow ? 'viewers' : 'world')) === 'viewers' && max > 0;
  // Taller on narrow screens and when zoomed in: the map stays readable on phones.
  const height = Math.round(width * (zoom ? (narrow ? 0.85 : 0.55) : narrow ? 0.62 : 0.47));
  const focus = useMemo(() => COUNTRIES.filter((c) => (counts.get(c.code) ?? 0) > 0), [counts]);
  const path = useMemo(() => {
    const pad = zoom ? Math.round(width * 0.08) : 4;
    const target = { type: 'FeatureCollection', features: zoom && focus.length ? focus : COUNTRIES } as GeoPermissibleObjects;
    const projection = geoNaturalEarth1().fitExtent([[pad, pad], [width - pad, height - pad]], target);
    // Never closer than about one large country fills the map (a single small one would be a blob).
    const world = geoNaturalEarth1().fitSize([width, height], { type: 'FeatureCollection', features: COUNTRIES } as GeoPermissibleObjects);
    if (projection.scale() > world.scale() * 6) {
      projection.scale(world.scale() * 6);
      const [cx, cy] = geoPath(projection).centroid(target);
      const [tx, ty] = projection.translate();
      projection.translate([tx + width / 2 - cx, ty + height / 2 - cy]);
    }
    return geoPath(projection);
  }, [width, height, zoom, focus]);
  const top = [...counts.entries()].sort((a, b) => b[1] - a[1]);

  return (
    <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_240px]">
      <div className="min-w-0">
        {max > 0 && (
          <div className="mb-2 flex justify-end">
            <Segmented<'world' | 'viewers'> value={zoom ? 'viewers' : 'world'} onChange={setView} options={[
              { value: 'world', label: t('admin.map_world') }, { value: 'viewers', label: t('admin.map_zoom') },
            ]} />
          </div>
        )}
        <div ref={box} className="relative" onMouseLeave={() => setHover(null)}>
          <svg width={width} height={height} viewBox={`0 0 ${width} ${height}`} className="block max-w-full" role="img" aria-label={t('admin.map_aria')}>
            {COUNTRIES.map((c, i) => {
              const n = counts.get(c.code) ?? 0;
              const on = selected === c.code;
              return (
                <path key={c.code || `x${i}`} d={path(c) ?? ''} fill={fill(n, max)}
                  stroke={on ? 'var(--text)' : 'var(--surface)'} strokeWidth={on ? 1.5 : 0.5}
                  className={n > 0 ? 'cursor-pointer transition-opacity hover:opacity-80' : undefined}
                  onMouseMove={(e) => {
                    const r = box.current!.getBoundingClientRect();
                    setHover({ code: c.code, x: e.clientX - r.left, y: e.clientY - r.top });
                  }}
                  onClick={() => n > 0 && onSelect(on ? '' : c.code)} />
              );
            })}
          </svg>
          {hover && hover.code && (
            <div className="pointer-events-none absolute z-10 rounded-md border border-border bg-surface px-3 py-2 text-xs shadow-pop"
              style={{ left: Math.min(hover.x + 12, width - 170), top: Math.max(hover.y - 44, 0) }}>
              <div className="font-medium text-text">{flag(hover.code)} {countryName(hover.code, lang)}</div>
              <div className="tabular text-text-2">{t('admin.n_viewers', { n: counts.get(hover.code) ?? 0 })}</div>
            </div>
          )}
        </div>
        {max > 0 && (
          <div className="mt-2 flex items-center gap-2 text-xs text-muted">
            <span className="tabular">1</span>
            <span className="h-2 w-40 rounded-full" style={{ background: `linear-gradient(to right, ${fill(1, max)}, ${fill(max, max)})` }} />
            <span className="tabular">{max}</span>
            <span>{t('admin.map_viewers_legend')}</span>
          </div>
        )}
      </div>
      <div className="min-w-0">
        <h4 className="mb-2 text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.map_top_countries')}</h4>
        {top.length === 0 ? (
          <p className="text-[13px] text-muted">{noCountry > 0 ? t('admin.map_none_known', { n: noCountry }) : t('admin.empty_connections')}</p>
        ) : (
          <ul className="space-y-1">
            {top.slice(0, 10).map(([code, n]) => (
              <li key={code}>
                <button type="button" onClick={() => onSelect(selected === code ? '' : code)}
                  className={`w-full rounded-md px-2 py-1.5 text-left text-[13px] hover:bg-surface-2 ${selected === code ? 'bg-primary-soft' : ''}`}>
                  <div className="flex items-center gap-2">
                    <span>{flag(code)}</span>
                    <span className="min-w-0 flex-1 truncate text-text">{code ? countryName(code, lang) : t('admin.map_unknown')}</span>
                    <span className="tabular font-medium text-text">{n}</span>
                  </div>
                  <div className="mt-1 h-1 rounded-full bg-surface-3"><div className="h-full rounded-full bg-primary" style={{ width: `${(n / Math.max(max, 1)) * 100}%` }} /></div>
                </button>
              </li>
            ))}
          </ul>
        )}
        {top.length > 0 && noCountry > 0 && <p className="mt-2 px-2 text-xs text-muted">{t('admin.map_no_country_note', { n: noCountry })}</p>}
      </div>
    </div>
  );
}
