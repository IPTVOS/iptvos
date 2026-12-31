import { useState } from 'react';
import { useI18n } from '../../lib/i18n';
import type { ImportAction, ImportEntry } from '../../lib/types';
import { Alert, Button, Field, Input, Modal, Segmented, Select } from '../../components/ui';
import { canBackUp, type Edit } from './plan';

/** Category choice for a channel: value "id:12" (existing) or "name:Foo" (a new category of this import). */
export interface CategoryOption { value: string; label: string; type: 'live' | 'vod'; group: 'new' | 'existing' }

/** Edits one channel of the review: name, logo, EPG id, category and – for a duplicate – the action. */
export function EntryModal({ entry, edit, action, live, groupCategory, categories, onSave, onClose }: {
  entry: ImportEntry;
  edit: Edit | undefined;
  action: ImportAction;
  live: boolean;
  groupCategory: string;
  categories: CategoryOption[];
  onSave: (edit: Edit | undefined) => void;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const [name, setName] = useState(edit?.name ?? entry.name);
  const [logo, setLogo] = useState(edit?.logo ?? entry.logo ?? '');
  const [tvg, setTvg] = useState(edit?.tvg_id ?? entry.tvg_id ?? '');
  const [category, setCategory] = useState(edit?.category ?? '');
  const [act, setAct] = useState<ImportAction>(action);
  const m = entry.match;

  const save = () => {
    // only what differs from the playlist counts as a change
    const out: Edit = { ...(edit?.action ? { action: edit.action } : {}) };
    if (act !== action) out.action = act;
    if (name.trim() && name.trim() !== entry.name) out.name = name.trim();
    if (logo.trim() !== (entry.logo ?? '')) out.logo = logo.trim();
    if (tvg.trim() !== (entry.tvg_id ?? '')) out.tvg_id = tvg.trim();
    if (category) out.category = category;
    onSave(Object.keys(out).length ? out : undefined);
  };
  const actions: { value: ImportAction; label: string }[] = [
    { value: 'skip', label: t('admin.import_act_skip') },
    ...(m ? [{ value: 'update' as const, label: t('admin.import_act_update') }] : []),
    ...(canBackUp(entry, live) ? [{ value: 'backup' as const, label: t('admin.import_act_backup') }] : []),
    { value: 'add', label: t('admin.import_act_add') },
  ];
  const updating = !!m && act === 'update';
  const backup = !!m && act === 'backup';
  return (
    <Modal open onClose={onClose} width={620} title={t('admin.import_edit_channel')} description={<span className="font-mono text-xs break-all">{entry.url}</span>}
      onSubmit={(e) => { e.preventDefault(); save(); }}
      footer={<>
        {edit && <Button className="mr-auto" onClick={() => onSave(undefined)}>{t('admin.import_reset')}</Button>}
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary">{t('admin.save')}</Button>
      </>}>
      <div className="space-y-4">
        {m && (
          <div className="space-y-2">
            <Alert tone={m.by === 'url' ? 'info' : 'warning'}>
              {(() => {
                const v = { name: m.name, id: m.id, category: m.category || '–' };
                switch (m.by) {
                  case 'url': return t('admin.import_match_url_long', v);
                  case 'stream': return t('admin.import_match_stream_long', v);
                  case 'tvg': return t('admin.import_match_tvg_long', v);
                  default: return t('admin.import_match_name_long', v);
                }
              })()}
              {m.taken && <div className="mt-1">{t(m.other_country ? 'admin.import_match_other_country' : 'admin.import_match_taken')}</div>}
            </Alert>
            <Segmented<ImportAction> value={act} onChange={setAct} options={actions} />
            {updating && <p className="text-xs text-muted">{t('admin.import_update_hint')}</p>}
            {backup && <p className="text-xs text-muted">{t('admin.import_backup_hint')}</p>}
          </div>
        )}
        {!backup && <Field label={t('admin.col_name')} hint={updating ? t('admin.import_update_name_hint') : undefined}>
          {(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={200} required />}
        </Field>}
        {!backup && <Field label={t('admin.import_logo_url')}>
          {(id) => (
            <div className="flex items-center gap-2">
              {logo.trim() ? <img src={logo.trim()} alt="" className="size-9 shrink-0 rounded border border-border object-contain" /> : <span className="size-9 shrink-0 rounded border border-dashed border-border" />}
              <Input id={id} value={logo} onChange={(e) => setLogo(e.target.value)} maxLength={2048} placeholder="https://…" className="font-mono text-[13px]" />
            </div>
          )}
        </Field>}
        {!backup && <Field label={t('admin.import_epg_id')}>
          {(id) => <Input id={id} value={tvg} onChange={(e) => setTvg(e.target.value)} maxLength={200} className="font-mono text-[13px]" />}
        </Field>}
        {!updating && !backup && (
          <Field label={t('admin.col_category')}>
            {(id) => (
              <Select id={id} value={category} onChange={(e) => setCategory(e.target.value)}>
                <option value="">{t('admin.import_group_category', { name: groupCategory })}</option>
                {categories.some((c) => c.group === 'new') && (
                  <optgroup label={t('admin.import_new_categories')}>
                    {categories.filter((c) => c.group === 'new').map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                  </optgroup>
                )}
                <optgroup label={t('admin.import_existing_categories')}>
                  {categories.filter((c) => c.group === 'existing').map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
                </optgroup>
              </Select>
            )}
          </Field>
        )}
      </div>
    </Modal>
  );
}
