import { useState } from 'react';
import { CircleCheck, RotateCcw, Trash2 } from 'lucide-react';
import { useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../../lib/i18n';
import { Alert, Field, FormModal, Input, cn } from '../../components/ui';
import { sfApi, type Detail, type Storefront, type Theme } from './api';
import { errText, ThemeThumb } from './shared';

// The two hard steps of a storefront's life, each confirmed by typing its
// name: Reset (written again from a theme picked, as if it were new) and
// Delete (at once, without the 30 days a closed one is kept).

const same = (typed: string, name: string) => {
  const norm = (v: string) => v.trim().split(/\s+/).join(' ').toLowerCase();
  return norm(typed) !== '' && norm(typed) === norm(name);
};

type Front = Pick<Storefront, 'id' | 'name' | 'theme_id' | 'status' | 'is_default' | 'landing'>;

function ConfirmName({ name, value, onChange }: { name: string; value: string; onChange: (v: string) => void }) {
  const { t } = useI18n();
  return (
    <Field label={t('admin.sf_confirm_name', { name })} required>
      {(id) => <Input id={id} value={value} maxLength={80} autoComplete="off" spellCheck={false} onChange={(e) => onChange(e.target.value)} />}
    </Field>
  );
}

/**
 * Reset: the theme picked (the wizard's pictures), what goes and what stays, the name typed.
 * run does the reset (the editor starts again from its answer); without it the lists reload.
 */
export function ResetDialog({ f, themes, onClose, run }: { f: Front; themes: Theme[]; onClose: () => void; run?: (themeID: string, name: string) => Promise<unknown> }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [theme, setTheme] = useState(f.theme_id);
  const [name, setName] = useState('');
  return (
    <FormModal title={t('admin.sf_reset_title', { name: f.name })} description={t('admin.sf_reset_desc')} onClose={onClose} width={860}
      submitLabel={t('admin.sf_reset')} submitVariant="danger" submitIcon={<RotateCcw />} submitDisabled={!same(name, f.name) || !theme}
      success={t('admin.sf_reset_done')}
      onSubmit={async () => {
        try {
          if (run) await run(theme, name);
          else {
            const d: Detail = await sfApi.reset(f.id, theme, name);
            qc.setQueryData(['storefront', f.id], d);
            qc.invalidateQueries({ queryKey: ['storefronts'] });
          }
        } catch (e) { throw new Error(errText(e, t)); }
      }}>
      <div className="space-y-4">
        <Alert tone="danger" title={t('admin.sf_reset_warning')}>
          {f.status === 'published' ? t('admin.sf_reset_live') : null}
          {f.is_default ? <span className="block">{t(f.landing === 'spa' ? 'admin.sf_reset_default_spa' : 'admin.sf_reset_default')}</span> : null}
        </Alert>
        <div>
          <p className="mb-2 text-sm font-medium text-text">{t('admin.sf_reset_theme')}</p>
          <div role="radiogroup" aria-label={t('admin.sf_reset_theme')} className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            {themes.map((x) => {
              const on = x.id === theme;
              return (
                <button key={x.id} type="button" role="radio" aria-checked={on} onClick={() => setTheme(x.id)}
                  className={cn('overflow-hidden rounded-lg border-2 bg-surface text-left transition-shadow focus-visible:ring-3 focus-visible:ring-[var(--ring)] focus-visible:outline-none',
                    on ? 'border-primary shadow-md' : 'border-border hover:border-border-strong hover:shadow-sm')}>
                  <ThemeThumb theme={x} />
                  <span className="flex items-center gap-2 border-t border-border px-3 py-2">
                    <span className="min-w-0 flex-1 truncate text-sm font-semibold text-text">{x.name}</span>
                    {x.id === f.theme_id && <span className="text-xs text-muted">{t('admin.sf_reset_current')}</span>}
                    {on && <CircleCheck className="size-4 shrink-0 text-primary" />}
                  </span>
                </button>
              );
            })}
          </div>
        </div>
        <div className="grid gap-3 text-[13px] sm:grid-cols-2">
          <div className="rounded-md border border-border px-3 py-2">
            <p className="font-semibold text-danger">{t('admin.sf_reset_replaced')}</p>
            <p className="mt-1 text-text-2">{t('admin.sf_reset_replaced_list')}</p>
          </div>
          <div className="rounded-md border border-border px-3 py-2">
            <p className="font-semibold text-success">{t('admin.sf_reset_kept')}</p>
            <p className="mt-1 text-text-2">{t('admin.sf_reset_kept_list')}</p>
          </div>
        </div>
        <ConfirmName name={f.name} value={name} onChange={setName} />
      </div>
    </FormModal>
  );
}

/** Delete at once: the name typed. onDone runs after it is gone (the editor goes back to the list). */
export function DeleteDialog({ f, onClose, onDone }: { f: Front; onClose: () => void; onDone?: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [name, setName] = useState('');
  return (
    <FormModal title={t('admin.sf_delete_now_title', { name: f.name })} description={t('admin.sf_delete_now_desc', { days: 30 })} onClose={onClose}
      submitLabel={t('admin.sf_delete_shop')} submitVariant="danger" submitIcon={<Trash2 />} submitDisabled={!same(name, f.name)} success={t('admin.sf_deleted')}
      onSubmit={async () => {
        try { await sfApi.remove(f.id, name); } catch (e) { throw new Error(errText(e, t)); }
        qc.invalidateQueries({ queryKey: ['storefronts'] });
        qc.removeQueries({ queryKey: ['storefront', f.id] });
        onDone?.();
      }}>
      <ConfirmName name={f.name} value={name} onChange={setName} />
    </FormModal>
  );
}
