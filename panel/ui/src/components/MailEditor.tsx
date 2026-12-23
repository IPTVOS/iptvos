import { useEffect, useState, type ReactNode } from 'react';
import { EditorContent, useEditor, useEditorState, type Editor } from '@tiptap/react';
import StarterKit from '@tiptap/starter-kit';
import Link from '@tiptap/extension-link';
import TextAlign from '@tiptap/extension-text-align';
import Image from '@tiptap/extension-image';
import { Placeholder } from '@tiptap/extensions';
import {
  AlignCenter, AlignLeft, AlignRight, Bold, Braces, Heading1, Heading2, Heading3, ImageIcon, Italic, Link2, List, ListOrdered,
  Minus, MousePointerClick, Quote, Redo2, RemoveFormatting, Strikethrough, Underline, Undo2,
} from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Field, FormModal, Input, Menu, cn } from './ui';

/** Links that can be a button (data-button): the e-mail shows them as one. */
const MailLink = Link.extend({
  addAttributes() {
    return {
      ...this.parent?.(),
      button: {
        default: null,
        parseHTML: (el: HTMLElement) => (el.hasAttribute('data-button') ? 'true' : null),
        renderHTML: (a: { button?: string | null }) => (a.button ? { 'data-button': '' } : {}),
      },
    };
  },
}).configure({ openOnClick: false, autolink: true, protocols: ['mailto'], HTMLAttributes: { rel: null, target: null } });

export const PLACEHOLDERS = ['name', 'email', 'panel_name', 'panel_url', 'plan', 'paid_until', 'customer_url', 'signup_url', 'site_url'];

/**
 * The newsletter's editor: headings, text, lists, quotes, alignment, links,
 * buttons, images, dividers and placeholders ({{name}}); the HTML goes to
 * the vendor app, which makes it fit for e-mail.
 */
export function MailEditor({ value, onChange, placeholder, placeholders }: { value: string; onChange: (html: string) => void; placeholder?: string; placeholders?: { key: string; label: string }[] }) {
  const editor = useEditor({
    extensions: [
      StarterKit.configure({ link: false, heading: { levels: [1, 2, 3] }, code: false, codeBlock: false }),
      MailLink,
      TextAlign.configure({ types: ['heading', 'paragraph'] }),
      Image.configure({ inline: false }),
      Placeholder.configure({ placeholder: placeholder ?? '' }),
    ],
    content: value,
    immediatelyRender: false,
    editorProps: { attributes: { class: 'mail-doc min-h-[420px] px-5 py-4 focus:outline-none', spellcheck: 'true' } },
    onUpdate: ({ editor: e }) => onChange(e.isEmpty ? '' : e.getHTML()),
  });
  // a template or another campaign loaded from outside
  useEffect(() => {
    if (editor && value !== editor.getHTML() && !(value === '' && editor.isEmpty)) editor.commands.setContent(value, { emitUpdate: false });
  }, [value, editor]);
  return (
    <div className="overflow-hidden rounded-xl border border-border bg-surface focus-within:border-primary focus-within:ring-1 focus-within:ring-primary">
      {editor && <Toolbar editor={editor} placeholders={placeholders} />}
      <EditorContent editor={editor} />
    </div>
  );
}

function Toolbar({ editor, placeholders }: { editor: Editor; placeholders?: { key: string; label: string }[] }) {
  const { t } = useI18n();
  const [dialog, setDialog] = useState<'link' | 'button' | 'image' | null>(null);
  const s = useEditorState({
    editor,
    selector: ({ editor: e }) => ({
      bold: e.isActive('bold'), italic: e.isActive('italic'), underline: e.isActive('underline'), strike: e.isActive('strike'),
      h1: e.isActive('heading', { level: 1 }), h2: e.isActive('heading', { level: 2 }), h3: e.isActive('heading', { level: 3 }),
      ul: e.isActive('bulletList'), ol: e.isActive('orderedList'), quote: e.isActive('blockquote'), link: e.isActive('link'),
      left: e.isActive({ textAlign: 'left' }), center: e.isActive({ textAlign: 'center' }), right: e.isActive({ textAlign: 'right' }),
      undo: e.can().undo(), redo: e.can().redo(),
    }),
  });
  const c = () => editor.chain().focus();
  const B = ({ on, label, icon, run, disabled }: { on?: boolean; label: string; icon: ReactNode; run: () => void; disabled?: boolean }) => (
    <button type="button" title={label} aria-label={label} aria-pressed={on} disabled={disabled} onMouseDown={(e) => e.preventDefault()} onClick={run}
      className={cn('grid size-8 place-items-center rounded-md text-text-2 transition hover:bg-surface-3 hover:text-text disabled:opacity-40 [&_svg]:size-4',
        on && 'bg-primary-soft text-primary hover:bg-primary-soft hover:text-primary')}>{icon}</button>
  );
  const Sep = () => <span className="mx-1 h-5 w-px bg-border" />;
  return (
    <div className="sticky top-0 z-10 flex flex-wrap items-center gap-0.5 border-b border-border bg-surface-2/90 px-2 py-1.5 backdrop-blur">
      <B label={t('vendor.ed_undo')} icon={<Undo2 />} run={() => c().undo().run()} disabled={!s.undo} />
      <B label={t('vendor.ed_redo')} icon={<Redo2 />} run={() => c().redo().run()} disabled={!s.redo} />
      <Sep />
      <B label={t('vendor.ed_h1')} on={s.h1} icon={<Heading1 />} run={() => c().toggleHeading({ level: 1 }).run()} />
      <B label={t('vendor.ed_h2')} on={s.h2} icon={<Heading2 />} run={() => c().toggleHeading({ level: 2 }).run()} />
      <B label={t('vendor.ed_h3')} on={s.h3} icon={<Heading3 />} run={() => c().toggleHeading({ level: 3 }).run()} />
      <Sep />
      <B label={t('vendor.ed_bold')} on={s.bold} icon={<Bold />} run={() => c().toggleBold().run()} />
      <B label={t('vendor.ed_italic')} on={s.italic} icon={<Italic />} run={() => c().toggleItalic().run()} />
      <B label={t('vendor.ed_underline')} on={s.underline} icon={<Underline />} run={() => c().toggleUnderline().run()} />
      <B label={t('vendor.ed_strike')} on={s.strike} icon={<Strikethrough />} run={() => c().toggleStrike().run()} />
      <Sep />
      <B label={t('vendor.ed_ul')} on={s.ul} icon={<List />} run={() => c().toggleBulletList().run()} />
      <B label={t('vendor.ed_ol')} on={s.ol} icon={<ListOrdered />} run={() => c().toggleOrderedList().run()} />
      <B label={t('vendor.ed_quote')} on={s.quote} icon={<Quote />} run={() => c().toggleBlockquote().run()} />
      <Sep />
      <B label={t('vendor.ed_left')} on={s.left} icon={<AlignLeft />} run={() => c().setTextAlign('left').run()} />
      <B label={t('vendor.ed_center')} on={s.center} icon={<AlignCenter />} run={() => c().setTextAlign('center').run()} />
      <B label={t('vendor.ed_right')} on={s.right} icon={<AlignRight />} run={() => c().setTextAlign('right').run()} />
      <Sep />
      <B label={t('vendor.ed_link')} on={s.link} icon={<Link2 />} run={() => setDialog('link')} />
      <B label={t('vendor.ed_button')} icon={<MousePointerClick />} run={() => setDialog('button')} />
      <B label={t('vendor.ed_image')} icon={<ImageIcon />} run={() => setDialog('image')} />
      <B label={t('vendor.ed_divider')} icon={<Minus />} run={() => c().setHorizontalRule().run()} />
      <Sep />
      <Menu label={t('vendor.ed_placeholder')} align="start"
        trigger={(p) => <button type="button" {...p} onMouseDown={(e) => e.preventDefault()} className="inline-flex h-8 items-center gap-1.5 rounded-md px-2 text-sm text-text-2 hover:bg-surface-3 hover:text-text [&_svg]:size-4"><Braces />{t('vendor.ed_placeholder')}</button>}
        items={(placeholders ?? PLACEHOLDERS.map((k) => ({ key: k, label: t(`vendor.ph_${k}`) }))).map(({ key: k, label: ph }) => ({ label: <span className="flex w-full justify-between gap-4"><span>{ph}</span><code className="text-xs text-text-2">{`{{${k}}}`}</code></span>,
          onSelect: () => c().insertContent(k === 'name' ? '{{name|there}}' : `{{${k}}}`).run() }))} />
      <B label={t('vendor.ed_clear')} icon={<RemoveFormatting />} run={() => c().unsetAllMarks().clearNodes().run()} />
      {dialog && <InsertDialog kind={dialog} editor={editor} onClose={() => setDialog(null)} />}
    </div>
  );
}

function InsertDialog({ kind, editor, onClose }: { kind: 'link' | 'button' | 'image'; editor: Editor; onClose: () => void }) {
  const { t } = useI18n();
  const sel = editor.state.doc.textBetween(editor.state.selection.from, editor.state.selection.to, ' ');
  const [url, setUrl] = useState(kind === 'link' ? (editor.getAttributes('link').href as string) ?? '' : kind === 'button' ? '{{customer_url}}' : 'https://');
  const [label, setLabel] = useState(kind === 'button' ? sel || t('vendor.ed_button_default') : '');
  const ok = /^(https:\/\/\S+|mailto:\S+|\{\{[a-z_]+(\|[^}]*)?\}\})$/.test(url.trim()) && (kind !== 'image' || url.startsWith('https://')) && (kind !== 'button' || label.trim() !== '');
  const apply = () => {
    const u = url.trim();
    const c = editor.chain().focus();
    if (kind === 'link') {
      if (!u) c.extendMarkRange('link').unsetLink().run();
      else if (editor.state.selection.empty) c.insertContent({ type: 'text', text: u, marks: [{ type: 'link', attrs: { href: u } }] }).run();
      else c.extendMarkRange('link').setLink({ href: u }).run();
    } else if (kind === 'button') {
      c.insertContent({ type: 'paragraph', content: [{ type: 'text', text: label.trim(), marks: [{ type: 'link', attrs: { href: u, button: 'true' } }] }] }).run();
    } else {
      c.setImage({ src: u, alt: label.trim() }).run();
    }
  };
  return (
    <FormModal onClose={onClose} title={t(`vendor.ed_${kind}`)} width={460} onSubmit={apply} success={false}
      cancelLabel={t('vendor.cancel')} submitLabel={t('vendor.ed_insert')} submitDisabled={!ok && !(kind === 'link' && !url.trim())}>
      <div className="space-y-4">
        {kind !== 'link' && <Field label={kind === 'button' ? t('vendor.ed_button_label') : t('vendor.ed_image_alt')}>{(id) => <Input id={id} value={label} onChange={(e) => setLabel(e.target.value)} autoFocus={kind === 'button'} />}</Field>}
        <Field label={kind === 'image' ? t('vendor.ed_image_url') : t('vendor.ed_url')} hint={kind === 'image' ? t('vendor.ed_image_hint') : t('vendor.ed_url_hint')}>
          {(id) => <Input id={id} value={url} onChange={(e) => setUrl(e.target.value)} autoFocus={kind !== 'button'} placeholder="https://…" />}</Field>
        {kind !== 'image' && (
          <div className="flex flex-wrap gap-1.5">
            {['customer_url', 'panel_url', 'signup_url', 'site_url'].map((k) => (
              <button key={k} type="button" onClick={() => setUrl(`{{${k}}}`)} className="rounded-full border border-border px-2.5 py-1 text-xs text-text-2 hover:border-primary hover:text-primary">{t(`vendor.ph_${k}`)}</button>
            ))}
          </div>
        )}
      </div>
    </FormModal>
  );
}
