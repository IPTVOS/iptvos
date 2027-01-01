import { useMemo, useState } from 'react';
import { LayoutTemplate, Plus, Save, Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { categoryKey, pickContent, withPrefix } from '../lib/catalogTemplates';
import { useApplyTemplate, useBouquets, useCatalogTemplates, useCategories, useDeleteTemplate, useSaveTemplate } from '../lib/queries';
import type { CatalogContent } from '../lib/types';
import { Alert, Badge, Button, Checkbox, Field, FormModal, Input, Select, Skeleton, useDeleteAction, useToast } from '../components/ui';

const none: CatalogContent = { categories: [], bouquets: [] };

/** The button on the category and the bouquet page, with its dialog. */
export function TemplatesButton() {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button icon={<LayoutTemplate />} onClick={() => setOpen(true)}>{t('admin.templates')}</Button>
      {open && <TemplatesModal onClose={() => setOpen(false)} />}
    </>
  );
}

function TemplatesModal({ onClose }: { onClose: () => void }) {
  const { t, lang, languageName } = useI18n();
  const toast = useToast();
  const deleteWith = useDeleteAction();
  const [language, setLanguage] = useState(lang);
  const [which, setWhich] = useState('live');
  const [prefix, setPrefix] = useState('');
  const [skip, setSkip] = useState<Set<string>>(new Set());
  const [name, setName] = useState('');
  const q = useCatalogTemplates(language);
  const cats = useCategories();
  const bouquets = useBouquets();
  const apply = useApplyTemplate();
  const save = useSaveTemplate();
  const del = useDeleteTemplate();

  const own = q.data?.own.find((x) => `own-${x.id}` === which);
  const content = withPrefix(own ?? q.data?.ready.find((x) => x.key === which) ?? none, prefix);
  const hasCategory = useMemo(() => new Set((cats.data ?? []).map((c) => categoryKey(c.category_type, c.name))), [cats.data]);
  const hasBouquet = useMemo(() => new Set((bouquets.data ?? []).map((b) => b.name.trim().toLowerCase())), [bouquets.data]);
  const pick = pickContent(content, skip, hasCategory, hasBouquet);
  const n = pick.categories.filter((c) => !hasCategory.has(categoryKey(c.type, c.name))).length + pick.bouquets.length;
  const choose = (w: string) => { setWhich(w); setSkip(new Set()); };
  const toggle = (k: string) => setSkip((s) => { const x = new Set(s); if (!x.delete(k)) x.add(k); return x; });

  const group = (title: string, rows: { key: string; name: string; there: boolean; adult?: boolean; note?: string }[]) => rows.length > 0 && (
    <section key={title}>
      <h3 className="mb-2 text-xs font-semibold tracking-wide text-muted uppercase">{title}</h3>
      <ul className="grid gap-x-4 gap-y-2 sm:grid-cols-2">
        {rows.map((r) => (
          <li key={r.key} className="flex min-w-0 items-start justify-between gap-2">
            <Checkbox checked={!r.there && !skip.has(r.key)} disabled={r.there} onChange={() => toggle(r.key)} label={r.name} description={r.note} />
            {r.there ? <Badge tone="neutral">{t('admin.tpl_there')}</Badge> : r.adult && <Badge tone="danger">18+</Badge>}
          </li>
        ))}
      </ul>
    </section>
  );
  const ofType = (type: string) => content.categories.map((c, i) => ({ c, i })).filter((x) => x.c.type === type)
    .map(({ c, i }) => ({ key: `c${i}`, name: c.name, there: hasCategory.has(categoryKey(c.type, c.name)), adult: c.adult }));
  const saveOwn = () => save.mutate(name, { onSuccess: (x) => { setName(''); setPrefix(''); choose(`own-${x.id}`); toast(t('admin.saved')); }, onError: (e) => toast(e.message, 'error') });

  return (
    <FormModal onClose={onClose} width={720} title={t('admin.templates')} description={t('admin.tpl_sub')}
      submitLabel={t('admin.tpl_create', { n })} submitIcon={<Plus />} submitDisabled={n === 0} success={false}
      onSubmit={() => apply.mutateAsync(pick).then((r) => toast(t('admin.tpl_made', { categories: r.categories, bouquets: r.bouquets })))}
      extraFooter={own && <Button variant="ghost" icon={<Trash2 />} onClick={() => deleteWith({
        title: t('admin.tpl_delete', { name: own.name }), description: t('admin.tpl_delete_desc'),
        action: () => del.mutateAsync(own.id).then(() => choose('live')),
      })}>{t('admin.delete')}</Button>}>
      <div className="grid gap-4 sm:grid-cols-3">
        <Field label={t('admin.tpl_which')}>{(id) => (
          <Select id={id} value={which} onChange={(e) => choose(e.target.value)}>
            <optgroup label={t('admin.tpl_ready')}>
              {(q.data?.ready ?? []).map((x) => <option key={x.key} value={x.key}>{t(`admin.tpl_${x.key}`)}</option>)}
            </optgroup>
            {!!q.data?.own.length && <optgroup label={t('admin.tpl_own')}>{q.data.own.map((x) => <option key={x.id} value={`own-${x.id}`}>{x.name}</option>)}</optgroup>}
          </Select>
        )}</Field>
        <Field label={t('admin.tpl_language')}>{(id) => (
          <Select id={id} value={language} disabled={!!own} onChange={(e) => setLanguage(e.target.value)}>
            {['en', 'de', 'es', 'fr', 'tr'].map((l) => <option key={l} value={l}>{languageName(l)}</option>)}
          </Select>
        )}</Field>
        <Field label={t('admin.tpl_prefix')}>{(id) => (
          <Input id={id} value={prefix} maxLength={20} placeholder="DE | " onChange={(e) => setPrefix(e.target.value)} />
        )}</Field>
      </div>
      {q.isError && <Alert tone="danger">{q.error.message}</Alert>}
      {!q.data && !q.isError && <Skeleton className="h-40" />}
      {group(t('admin.type_live'), ofType('live'))}
      {group(t('admin.type_vod'), ofType('vod'))}
      {group(t('admin.type_series'), ofType('series'))}
      {group(t('admin.nav_bouquets'), content.bouquets.map((b, i) => ({
        key: `b${i}`, name: b.name, there: hasBouquet.has(b.name.trim().toLowerCase()), note: t('admin.tpl_holds', { n: (b.categories ?? []).filter((i) => !skip.has(`c${i}`)).length }),
      })))}
      <section className="border-t border-border pt-5">
        <Field label={t('admin.tpl_save')} hint={t('admin.tpl_save_hint')}>{(id) => (
          <div className="flex gap-2">
            <Input id={id} value={name} maxLength={100} placeholder={t('admin.tpl_save_name')} onChange={(e) => setName(e.target.value)}
              onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (name.trim() && !save.isPending) saveOwn(); } }} />{/* the modal is the form: Enter would create the categories */}
            <Button icon={<Save />} disabled={!name.trim()} loading={save.isPending} onClick={saveOwn}>{t('admin.save')}</Button>
          </div>
        )}</Field>
      </section>
    </FormModal>
  );
}
