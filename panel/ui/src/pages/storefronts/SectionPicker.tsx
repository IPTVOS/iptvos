import { useState, type CSSProperties, type ReactNode } from 'react';
import { FileText } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { EmptyState, Modal, SearchInput, cn } from '../../components/ui';
import { SECTION_ICON } from './SectionForms';

// "Add section": the section types grouped by what they do on a page, each
// with a line on what it is for and a small picture of how it looks. The
// one picked is written for the storefront (the copy bank) and put where the
// picker was opened: above or below a section, or at the end.

/** A pick of the picker: a section type, or a block of legal text (a text section that starts empty). */
export type SectionChoice = { type: string; legal?: boolean };

const GROUPS: { key: string; items: SectionChoice[] }[] = [
  { key: 'intro', items: [{ type: 'hero' }, { type: 'features' }, { type: 'stats' }] },
  { key: 'offer', items: [{ type: 'pricing' }, { type: 'compare' }, { type: 'cta' }, { type: 'channels' }] },
  { key: 'trust', items: [{ type: 'reviews' }, { type: 'logos' }, { type: 'devices' }] },
  { key: 'help', items: [{ type: 'how' }, { type: 'faq' }, { type: 'troubleshoot' }, { type: 'contact' }] },
  { key: 'content', items: [{ type: 'richtext' }, { type: 'posts' }] },
  { key: 'legal', items: [{ type: 'payment' }, { type: 'richtext', legal: true }] },
];

export function SectionPicker({ types, where, onPick, onClose }: {
  /** the types this panel's server knows */
  types: string[];
  /** where the section goes, as a sentence */
  where: string;
  onPick: (c: SectionChoice) => void; onClose: () => void;
}) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const name = (c: SectionChoice) => t(c.legal ? 'admin.sf_secd_legal_name' : `admin.sf_sec_${c.type}`);
  const desc = (c: SectionChoice) => t(c.legal ? 'admin.sf_secd_legal' : `admin.sf_secd_${c.type}`);
  // a type the groups do not name (a newer server) is still offered, under Content
  const known = new Set(GROUPS.flatMap((g) => g.items.map((c) => c.type)));
  const groups = GROUPS.map((g) => ({
    ...g, items: [...g.items, ...(g.key === 'content' ? types.filter((x) => !known.has(x)).map((type): SectionChoice => ({ type })) : [])].filter((c) => types.includes(c.type)),
  }));
  const needle = q.trim().toLocaleLowerCase();
  const shown = groups.map((g) => ({ ...g, items: g.items.filter((c) => !needle || `${name(c)} ${desc(c)}`.toLocaleLowerCase().includes(needle)) })).filter((g) => g.items.length);
  return (
    <Modal open onClose={onClose} width={900} title={t('admin.sf_sec_add')} description={where}>
      <div className="space-y-5">
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.sf_secp_search')} className="sm:w-80" />
        {shown.length === 0 && <EmptyState icon={<FileText />} title={t('admin.sf_secp_none')} />}
        {shown.map((g) => (
          <section key={g.key} aria-labelledby={`secp-${g.key}`}>
            <h3 id={`secp-${g.key}`} className="mb-2 text-xs font-semibold tracking-wide text-muted uppercase">{t(`admin.sf_secg_${g.key}`)}</h3>
            <ul className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
              {g.items.map((c) => (
                <li key={`${c.type}${c.legal ? '-legal' : ''}`}>
                  <button type="button" onClick={() => { onPick(c); onClose(); }}
                    className="group flex h-full w-full flex-col overflow-hidden rounded-lg border border-border bg-surface text-left outline-none hover:border-primary focus-visible:ring-2 focus-visible:ring-primary">
                    <SectionThumb type={c.legal ? 'legal' : c.type} />
                    <span className="flex items-start gap-2.5 px-3 py-2.5">
                      <span className="grid size-7 shrink-0 place-items-center rounded-md bg-surface-3 text-text-2 group-hover:bg-primary-soft group-hover:text-primary [&_svg]:size-4">{SECTION_ICON[c.type] ?? <FileText />}</span>
                      <span className="min-w-0">
                        <span className="block text-sm font-medium text-text">{name(c)}</span>
                        <span className="block text-xs text-muted">{desc(c)}</span>
                      </span>
                    </span>
                  </button>
                </li>
              ))}
            </ul>
          </section>
        ))}
      </div>
    </Modal>
  );
}

// ---- the pictures -------------------------------------------------------------
// Shapes only, in the panel's colours: no words, no names.

const line = (w: string, extra?: CSSProperties): CSSProperties => ({ display: 'block', width: w, height: '0.32em', borderRadius: '1em', background: 'var(--border-strong)', ...extra });
const L = ({ w, s }: { w: string; s?: CSSProperties }) => <span style={line(w, s)} />;
const Head = ({ w = '40%', center }: { w?: string; center?: boolean }) => <span style={line(w, { height: '0.55em', background: 'var(--text-2)', margin: center ? '0 auto 0.6em' : '0 0 0.6em' })} />;
const Btn = ({ w = '4.2em', s }: { w?: string; s?: CSSProperties }) => <span style={{ display: 'inline-block', width: w, height: '1.2em', borderRadius: '0.35em', background: 'var(--primary)', ...s }} />;
const Box = ({ children, s }: { children?: ReactNode; s?: CSSProperties }) => (
  <span style={{ display: 'flex', flexDirection: 'column', gap: '0.35em', padding: '0.6em', borderRadius: '0.4em', background: 'var(--surface)', border: '0.08em solid var(--border)', flex: 1, minWidth: 0, ...s }}>{children}</span>
);
const Row = ({ children, s }: { children: ReactNode; s?: CSSProperties }) => <span style={{ display: 'flex', gap: '0.6em', ...s }}>{children}</span>;
const Dot = ({ c = 'var(--primary)', size = '1em', s }: { c?: string; size?: string; s?: CSSProperties }) => <span style={{ display: 'block', width: size, height: size, borderRadius: '50%', background: c, flex: 'none', ...s }} />;
const range = (n: number) => Array.from({ length: n }, (_, i) => i);

function art(type: string): ReactNode {
  switch (type) {
    case 'hero': return (
      <Row s={{ alignItems: 'center', height: '100%' }}>
        <span style={{ flex: 1 }}><Head w="85%" /><L w="70%" /><L w="55%" s={{ marginTop: '0.35em' }} /><Btn s={{ marginTop: '0.8em' }} /></span>
        <span style={{ flex: 1, alignSelf: 'stretch', borderRadius: '0.5em', background: 'linear-gradient(135deg, var(--primary), color-mix(in srgb, var(--primary) 25%, var(--surface-3)))' }} />
      </Row>
    );
    case 'features': return (<><Head center w="35%" /><Row>{range(3).map((i) => <Box key={i}><Dot size="0.9em" /><L w="70%" /><L w="90%" /></Box>)}</Row></>);
    case 'stats': return (<Row s={{ alignItems: 'center', height: '100%' }}>{range(4).map((i) => <span key={i} style={{ flex: 1, textAlign: 'center' }}><span style={line('60%', { height: '1em', margin: '0 auto 0.4em', background: 'var(--primary)' })} /><L w="70%" s={{ margin: '0 auto' }} /></span>)}</Row>);
    case 'pricing': return (<><Head center w="35%" /><Row>{range(3).map((i) => <Box key={i} s={i === 1 ? { borderColor: 'var(--primary)', transform: 'translateY(-0.3em)' } : undefined}><L w="50%" /><span style={line('60%', { height: '0.8em', background: 'var(--text-2)' })} /><L w="80%" /><Btn w="100%" s={{ height: '0.9em', opacity: i === 1 ? 1 : 0.45 }} /></Box>)}</Row></>);
    case 'compare': return (
      <><Head center w="35%" />
        <span style={{ display: 'grid', gridTemplateColumns: '1.4fr 1fr 1fr 1fr', gap: '0.35em 0.6em' }}>
          {range(16).map((i) => i % 4 === 0 ? <L key={i} w="80%" /> : i < 4 ? <span key={i} style={line('70%', { background: 'var(--text-2)' })} /> : <Dot key={i} size="0.5em" c={i % 3 ? 'var(--success)' : 'var(--border-strong)'} s={{ margin: '0 auto' }} />)}
        </span></>
    );
    case 'logos': return (<><Head center w="30%" /><span style={{ display: 'grid', gridTemplateColumns: 'repeat(6, 1fr)', gap: '0.45em' }}>{range(12).map((i) => <span key={i} style={{ aspectRatio: '1', borderRadius: '0.3em', background: 'var(--surface)', border: '0.08em solid var(--border)' }} />)}</span></>);
    case 'devices': return (
      <><Head center w="30%" />
        <Row s={{ alignItems: 'flex-end', justifyContent: 'center', gap: '1em' }}>
          <span style={{ width: '5em', height: '3em', borderRadius: '0.3em', border: '0.2em solid var(--text-2)' }} />
          <span style={{ width: '1.6em', height: '3em', borderRadius: '0.35em', border: '0.2em solid var(--text-2)' }} />
          <span style={{ width: '3.6em', height: '2.5em', borderRadius: '0.3em', border: '0.2em solid var(--text-2)' }} />
          <span style={{ width: '1.2em', height: '2.2em', borderRadius: '0.3em', background: 'var(--text-2)' }} />
        </Row></>
    );
    case 'how': return (
      <><Head center w="30%" />
        <Row s={{ alignItems: 'flex-start' }}>{range(3).map((i) => <span key={i} style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', gap: '0.35em' }}><Dot size="1.3em" /><L w="70%" /><L w="85%" /></span>)}</Row></>
    );
    case 'faq': return (<><Head w="40%" />{range(4).map((i) => <Row key={i} s={{ alignItems: 'center', justifyContent: 'space-between', padding: '0.35em 0', borderBottom: '0.08em solid var(--border)' }}><L w={`${60 - i * 7}%`} /><span style={{ color: 'var(--primary)', fontWeight: 700, lineHeight: 1 }}>+</span></Row>)}</>);
    case 'troubleshoot': return (<><Head w="45%" />{range(3).map((i) => <Box key={i} s={{ flexDirection: 'row', alignItems: 'center', marginBottom: '0.35em', padding: '0.4em' }}><Dot size="0.7em" c="var(--warning)" /><L w={`${65 - i * 10}%`} /></Box>)}</>);
    case 'reviews': return (<><Head center w="30%" /><Row>{range(3).map((i) => <Box key={i}><Row s={{ gap: '0.15em' }}>{range(5).map((j) => <Dot key={j} size="0.45em" c="var(--warning)" />)}</Row><L w="90%" /><L w="70%" /><Row s={{ alignItems: 'center', gap: '0.3em', marginTop: '0.2em' }}><Dot size="0.8em" c="var(--border-strong)" /><L w="40%" /></Row></Box>)}</Row></>);
    case 'payment': return (<><Head w="35%" /><Row>{range(4).map((i) => <span key={i} style={{ flex: 1, height: '1.6em', borderRadius: '0.3em', background: 'var(--surface)', border: '0.08em solid var(--border)' }} />)}</Row><L w="70%" s={{ marginTop: '0.7em' }} /></>);
    case 'richtext': return (<span style={{ display: 'flex', flexDirection: 'column', gap: '0.35em', padding: '0 12%' }}><Head w="50%" />{['95%', '100%', '88%', '96%', '60%'].map((w, i) => <L key={i} w={w} />)}</span>);
    case 'legal': return (<span style={{ display: 'flex', flexDirection: 'column', gap: '0.3em', padding: '0 12%' }}><Head w="40%" />{range(3).map((i) => <span key={i} style={{ display: 'flex', flexDirection: 'column', gap: '0.25em', marginTop: '0.2em' }}><span style={line('30%', { background: 'var(--text-2)' })} /><L w="100%" /><L w="85%" /></span>)}</span>);
    case 'cta': return (<span style={{ display: 'flex', height: '100%', alignItems: 'center' }}><Box s={{ alignItems: 'center', padding: '1em', background: 'color-mix(in srgb, var(--primary) 14%, var(--surface))', borderColor: 'transparent' }}><Head center w="55%" /><L w="40%" /><Btn s={{ marginTop: '0.5em' }} /></Box></span>);
    case 'contact': return (<Row s={{ height: '100%', alignItems: 'center' }}><span style={{ flex: 1 }}><Head w="70%" /><L w="85%" /><L w="60%" s={{ marginTop: '0.35em' }} /></span><Box s={{ flex: 1.2 }}><span style={{ height: '0.9em', borderRadius: '0.25em', border: '0.08em solid var(--border-strong)' }} /><span style={{ height: '1.8em', borderRadius: '0.25em', border: '0.08em solid var(--border-strong)' }} /><Btn w="45%" s={{ height: '0.9em' }} /></Box></Row>);
    case 'channels': return (<><Head w="40%" />{range(4).map((i) => <Row key={i} s={{ alignItems: 'center', padding: '0.25em 0' }}><span style={{ width: '1.2em', height: '0.8em', borderRadius: '0.15em', background: ['var(--primary)', 'var(--success)', 'var(--warning)', 'var(--text-2)'][i] }} /><L w="35%" /><span style={{ flex: 1 }} /><L w="15%" /></Row>)}</>);
    case 'posts': return (<><Head w="30%" /><Row>{range(3).map((i) => <Box key={i} s={{ padding: 0, overflow: 'hidden' }}><span style={{ height: '1.8em', background: 'color-mix(in srgb, var(--primary) 30%, var(--surface-3))' }} /><span style={{ display: 'flex', flexDirection: 'column', gap: '0.3em', padding: '0 0.5em 0.5em' }}><L w="80%" /><L w="60%" /></span></Box>)}</Row></>);
    default: return (<><Head w="40%" /><L w="90%" /><L w="70%" s={{ marginTop: '0.35em' }} /></>);
  }
}

/** A small picture of how a section of the type looks on a page. */
export function SectionThumb({ type, className }: { type: string; className?: string }) {
  return (
    <span aria-hidden className={cn('block aspect-[16/7] overflow-hidden border-b border-border bg-surface-2', className)} style={{ containerType: 'inline-size' }}>
      <span style={{ display: 'flex', flexDirection: 'column', justifyContent: 'center', height: '100%', padding: '6cqw 7cqw', fontSize: '3.2cqw', gap: '0.2em' }}>{art(type)}</span>
    </span>
  );
}
