import { useState } from 'react';
import { useSearchParams } from 'react-router';
import { Bookmark, BookmarkPlus, Settings2, Trash2 } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { readPref, writePref } from '../lib/browserPref';
import { useI18n } from '../lib/i18n';
import { MAX_VIEWS, parseViews, renameView, saveView, viewQuery, type SavedView } from '../lib/listParams';
import { Button, Field, FormModal, Input, Menu, Modal, useToast } from './ui';

/**
 * "Views" of a list's Toolbar: the filters, search and sort of the address under a name –
 * per list (`area`) and account, in this browser. Opening one sets the address.
 */
export function SavedViews({ area }: { area: string }) {
  const { t } = useI18n();
  const { admin } = useAuth();
  const toast = useToast();
  const [sp, setSp] = useSearchParams();
  const key = `views.${area}.${admin?.id ?? 0}`;
  const [stored, setStored] = useState<{ key: string; views: SavedView[] }>(() => ({ key, views: parseViews(readPref(key)) }));
  const views = stored.key === key ? stored.views : parseViews(readPref(key)); // another list on the same page component
  const [dialog, setDialog] = useState<'' | 'save' | 'manage'>('');
  const [name, setName] = useState('');
  const store = (v: SavedView[]) => { writePref(key, JSON.stringify(v)); setStored({ key, views: v }); };
  const query = viewQuery(sp);
  const current = views.find((v) => v.query === query);
  const full = views.length >= MAX_VIEWS && !views.some((v) => v.name === name.trim());

  return (
    <>
      <Menu label={t('admin.sv_views')}
        trigger={(p) => (
          <Button icon={<Bookmark />} aria-haspopup="menu" title={current?.name ?? t('admin.sv_views')} {...p}>
            <span className="hidden max-w-40 truncate md:inline">{current?.name ?? t('admin.sv_views')}</span>
          </Button>
        )}
        items={[
          ...views.map((v) => ({ label: <span className="block max-w-64 truncate">{v.name}</span>, icon: <Bookmark />, checked: v === current, onSelect: () => setSp(new URLSearchParams(v.query)) })),
          ...(views.length > 0 ? ['separator' as const] : []),
          { label: t('admin.sv_save'), icon: <BookmarkPlus />, onSelect: () => { setName(current?.name ?? ''); setDialog('save'); } },
          ...(views.length > 0 ? [{ label: t('admin.sv_manage'), icon: <Settings2 />, onSelect: () => setDialog('manage') }] : []),
        ]} />
      {dialog === 'save' && (
        <FormModal onClose={() => setDialog('')} title={t('admin.sv_save')} description={t('admin.sv_save_hint')} success={t('admin.saved')}
          error={full ? t('admin.sv_full', { n: MAX_VIEWS }) : null} submitDisabled={!name.trim() || full}
          onSubmit={() => store(saveView(views, { name: name.trim(), query }))}>
          <Field label={t('admin.sv_name')} hint={views.some((v) => v.name === name.trim()) ? t('admin.sv_replaces') : undefined}>
            {(id) => <Input id={id} value={name} maxLength={40} autoFocus onChange={(e) => setName(e.target.value)} />}
          </Field>
        </FormModal>
      )}
      {dialog === 'manage' && (
        <Modal open onClose={() => setDialog('')} width={480} title={t('admin.sv_manage')}
          footer={<Button variant="primary" onClick={() => setDialog('')}>{t('admin.done')}</Button>}>
          <ul className="space-y-3">
            {views.map((v, i) => (
              <li key={`${views.length}/${i}`} className="flex items-center gap-2">
                <div className="min-w-0 flex-1">
                  <Input defaultValue={v.name} maxLength={40} aria-label={t('admin.sv_name')}
                    onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); e.currentTarget.blur(); } }}
                    onBlur={(e) => {
                      const to = e.target.value.trim();
                      if (to === v.name) return;
                      const next = renameView(views, v.name, to);
                      if (next) store(next);
                      else { e.target.value = v.name; if (to) toast(t('admin.sv_name_taken'), 'error'); }
                    }} />
                </div>
                <Button icon={<Trash2 />} title={t('admin.delete')} aria-label={`${t('admin.delete')}: ${v.name}`}
                  onClick={() => { const rest = views.filter((x) => x !== v); store(rest); if (rest.length === 0) setDialog(''); }} />
              </li>
            ))}
          </ul>
        </Modal>
      )}
    </>
  );
}
