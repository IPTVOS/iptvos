import { useState, type ReactNode } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ArrowDown, ArrowUp, ExternalLink, Film, Globe, LayoutGrid, MonitorPlay, Pencil, Plus, Radio, Star, Trash2, Trophy, Tv, Users } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { ShopLogosCard } from './ShopLogos';
import { useShopCategories } from '../lib/queries';
import type { ShopCategory, Translations } from '../lib/types';
import {
  Alert, Badge, Button, buttonClass, Card, CardHeader, DataTable, actionsColumn, Modal, EmptyState, Field, Input, Menu, Segmented, Select, Switch, Textarea, useDeleteAction, useToast, type Column,
} from '../components/ui';

export const SHOP_ICONS: Record<string, ReactNode> = {
  tv: <Tv />, users: <Users />, monitor: <MonitorPlay />, radio: <Radio />, globe: <Globe />, trophy: <Trophy />, film: <Film />, star: <Star />,
};


/** Shop › Categories: the categories of the shop's top navigation and the channel logos the
 *  storefronts show – both shared by every storefront. */
export function ShopTab() {
  return (
    <div className="space-y-5">
      <CategoriesCard />
      <ShopLogosCard />
    </div>
  );
}

function CategoriesCard() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const cats = useShopCategories();
  const deleteWith = useDeleteAction();
  const [drawer, setDrawer] = useState<ShopCategory | 'new' | null>(null);
  const order = useMutation({
    mutationFn: (ids: number[]) => api('POST', '/api/admin/shop/categories/order', { ids }),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['shop-categories'] }),
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const del = useMutation({
    mutationFn: (id: number) => api('DELETE', `/api/admin/shop/categories/${id}`),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['shop-categories'] }),
  });
  const list = cats.data ?? [];
  const move = (i: number, d: number) => {
    const ids = list.map((c) => c.id);
    [ids[i], ids[i + d]] = [ids[i + d], ids[i]];
    order.mutate(ids);
  };
  const columns: Column<ShopCategory>[] = [
    {
      key: 'name', header: t('admin.col_name'), cell: (c) => (
        <span className="flex items-center gap-2 font-medium"><span className="text-primary [&_svg]:size-4">{SHOP_ICONS[c.icon]}</span>{c.name}
          {!c.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</span>
      ),
    },
    { key: 'slug', header: t('admin.shop_slug'), hideBelow: 'sm', cell: (c) => <span className="font-mono text-xs text-text-2">/shop/{c.slug}</span> },
    { key: 'n', header: t('admin.nav_packages'), align: 'right', cell: (c) => <span className="tabular">{c.packages}</span> },
    actionsColumn(t('admin.actions'), (c) => canWrite && (
        <span className="flex justify-end gap-1" onClick={(e) => e.stopPropagation()}>
          <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.move_up')} disabled={list.indexOf(c) === 0} onClick={() => move(list.indexOf(c), -1)} />
          <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.move_down')} disabled={list.indexOf(c) === list.length - 1} onClick={() => move(list.indexOf(c), 1)} />
          <Menu label={t('admin.actions')} items={[
            { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(c) }, 'separator',
            {
              label: t('admin.delete'), icon: <Trash2 />, danger: true,
              onSelect: () => deleteWith({ title: t('admin.shop_cat_delete', { name: c.name }), description: t('admin.shop_cat_delete_desc'), action: () => del.mutateAsync(c.id) }),
            },
          ]} />
        </span>
      ),
    'w-28'),
  ];
  return (
    <Card>
      <CardHeader icon={<LayoutGrid />} title={t('admin.shop_categories')} description={t('admin.shop_categories_sub')}
        actions={<div className="flex gap-2">
          <a href="/shop" target="_blank" rel="noopener" className={buttonClass({ size: 'sm' })}><ExternalLink />{t('admin.shop_open')}</a>
          {canWrite && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.shop_cat_new')}</Button>}
        </div>} />
      <DataTable rows={cats.data} columns={columns} rowKey={(c) => c.id} loading={cats.isLoading} onRowClick={canWrite ? (c) => setDrawer(c) : undefined}
        empty={<EmptyState icon={<LayoutGrid />} title={t('admin.shop_cat_empty')} description={t('admin.shop_cat_empty_desc')} />} />
      {drawer && <CategoryDrawer cat={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
    </Card>
  );
}

const slugify = (s: string) => s.toLowerCase().normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/ß/g, 'ss').replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 40);

function CategoryDrawer({ cat, onClose }: { cat?: ShopCategory; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [f, setF] = useState({ name: cat?.name ?? '', slug: cat?.slug ?? '', icon: cat?.icon ?? 'tv', headline: cat?.headline ?? '', description: cat?.description ?? '', enabled: cat?.enabled ?? true, translations: cat?.translations ?? {} });
  const [slugTouched, setSlugTouched] = useState(!!cat);
  const [error, setError] = useState<string | null>(null);
  const save = useMutation({
    mutationFn: () => cat ? api('PUT', `/api/admin/shop/categories/${cat.id}`, f) : api('POST', '/api/admin/shop/categories', f),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['shop-categories'] }),
  });
  const submit = async () => {
    try { await save.mutateAsync(); toast(t('admin.saved')); onClose(); } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={480} title={cat ? cat.name : t('admin.shop_cat_new')} description={t('admin.shop_categories_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending} disabled={!f.name.trim() || !f.slug}>{t('admin.save')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={f.name} placeholder="Germany"
        onChange={(e) => setF((x) => ({ ...x, name: e.target.value, slug: slugTouched ? x.slug : slugify(e.target.value) }))} />}</Field>
      <div className="grid grid-cols-2 gap-4">
        <Field label={t('admin.shop_slug')} hint={t('admin.shop_slug_hint')}>{(id) => <Input id={id} value={f.slug} className="font-mono"
          onChange={(e) => { setSlugTouched(true); setF((x) => ({ ...x, slug: slugify(e.target.value) })); }} />}</Field>
        <Field label={t('admin.shop_icon')}>
          {(id) => (
            <Select id={id} value={f.icon} onChange={(e) => setF((x) => ({ ...x, icon: e.target.value }))}>
              {Object.keys(SHOP_ICONS).map((k) => <option key={k} value={k}>{t(`admin.shop_icon_${k}`)}</option>)}
            </Select>
          )}
        </Field>
      </div>
      <Field label={t('admin.shop_cat_headline')} hint={t('admin.shop_cat_headline_hint')}>{(id) => <Input id={id} value={f.headline} onChange={(e) => setF((x) => ({ ...x, headline: e.target.value }))} placeholder="German TV in HD" />}</Field>
      <Field label={t('admin.shop_cat_description')}>{(id) => <Textarea id={id} rows={3} value={f.description} onChange={(e) => setF((x) => ({ ...x, description: e.target.value }))} />}</Field>
      <Switch checked={f.enabled} onChange={(v) => setF((x) => ({ ...x, enabled: v }))} label={t('admin.f_enabled')} description={t('admin.shop_cat_enabled_desc')} />
      <TranslationFields value={f.translations} onChange={(v) => setF((x) => ({ ...x, translations: v }))} main={{ name: f.name, headline: f.headline, description: f.description }}
        fields={[{ key: 'name', label: t('admin.col_name') }, { key: 'headline', label: t('admin.shop_cat_headline') }, { key: 'description', label: t('admin.shop_cat_description'), rows: 3 }]} />
      <p className="text-[13px] text-muted">{t('admin.shop_cat_assign_hint')}</p>
    </Modal>
  );
}

export function PackageShopFields({ category, featured, features, onCategory, onFeatured, onFeatures }: {
  category: number; featured: boolean; features: string;
  onCategory: (id: number) => void; onFeatured: (v: boolean) => void; onFeatures: (v: string) => void;
}) {
  const { t } = useI18n();
  const cats = useShopCategories();
  const manage = <Link to="/storefronts?tab=categories" className="font-medium text-primary underline">{t('admin.pkg_shop_categories_link')}</Link>;
  return (
    <>
      {cats.data && cats.data.length === 0 ? (
        // no category yet: say where they are made instead of an empty select
        <Alert tone="info">{t('admin.pkg_shop_no_categories')} {manage}</Alert>
      ) : (
        <Field label={t('admin.shop_category')} hint={<>{t('admin.shop_category_hint')} {manage}</>}>
          {(id) => (
            <Select id={id} value={category} onChange={(e) => onCategory(Number(e.target.value))}>
              <option value={0}>{t('admin.shop_category_none')}</option>
              {(cats.data ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
            </Select>
          )}
        </Field>
      )}
      <Switch checked={featured} onChange={onFeatured} label={t('admin.shop_featured')} description={t('admin.shop_featured_desc')} />
      <Field label={t('admin.shop_features')} hint={t('admin.shop_features_hint')}>
        {(id) => <Textarea id={id} rows={3} value={features} onChange={(e) => onFeatures(e.target.value)} placeholder={t('admin.shop_features_ph')} />}
      </Field>
    </>
  );
}

/**
 * Texts in the additional languages. English is the main text; an empty
 * translation shows the main text.
 */
export function TranslationFields({ value, onChange, fields, main }: {
  value: Translations; onChange: (v: Translations) => void; main: Record<string, string>;
  fields: { key: string; label: string; rows?: number }[];
}) {
  const { t, supported, languageName } = useI18n();
  const extra = supported.filter((l) => l !== 'en');
  const [lang, setLang] = useState(extra[0] ?? '');
  if (!extra.length) return null;
  const cur = value[lang] ?? {};
  const set = (k: string, v: string) => {
    const fields = { ...cur, [k]: v };
    if (!v.trim()) delete fields[k];
    const next = { ...value, [lang]: fields };
    if (!Object.keys(fields).length) delete next[lang];
    onChange(next);
  };
  return (
    <section className="space-y-3 border-t border-border pt-5">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.translations')}</h3>
        {extra.length > 1 && <Segmented size="sm" value={lang} onChange={setLang} options={extra.map((l) => ({ value: l, label: languageName(l) }))} />}
      </div>
      <p className="text-[13px] text-muted">{t('admin.translations_hint', { name: languageName(lang) })}</p>
      {fields.map((fd) => (
        <Field key={fd.key} label={`${fd.label} · ${languageName(lang)}`}>
          {(id) => fd.rows
            ? <Textarea id={id} rows={fd.rows} value={cur[fd.key] ?? ''} placeholder={main[fd.key]} onChange={(e) => set(fd.key, e.target.value)} />
            : <Input id={id} value={cur[fd.key] ?? ''} placeholder={main[fd.key]} onChange={(e) => set(fd.key, e.target.value)} />}
        </Field>
      ))}
    </section>
  );
}
