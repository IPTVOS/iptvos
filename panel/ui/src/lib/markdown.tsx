import type { ReactNode } from 'react';

/**
 * Light markdown: headings (#, ##, ###), lists (- or 1.), **bold**, *italic*,
 * `code`, ``` code blocks ```, [links](https://…) and paragraphs. It builds
 * React elements – never HTML – so the text cannot inject anything.
 *
 * `message`: a support message (vendor tickets; the e-mail shows it the same,
 * internal/mailkit/markdown.go). A line break stays one, bare links are
 * clickable and there are no headings – so a message written as plain text
 * looks as it always did.
 */
export function Markdown({ text, className, message }: { text: string; className?: string; message?: boolean }) {
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  const out: ReactNode[] = [];
  let para: string[] = [];
  let list: { ordered: boolean; items: string[] } | null = null;
  const flushPara = () => {
    if (para.length) out.push(message
      ? <p key={out.length} className="leading-relaxed whitespace-pre-wrap">{para.map((l, i) => <span key={i}>{i > 0 && <br />}{inline(l, true)}</span>)}</p>
      : <p key={out.length} className="leading-relaxed">{inline(para.join(' '))}</p>);
    para = [];
  };
  const flushList = () => {
    if (!list) return;
    const items = list.items.map((it, i) => <li key={i} className="pl-1">{inline(it, message)}</li>);
    out.push(list.ordered
      ? <ol key={out.length} className="list-decimal space-y-1 pl-6">{items}</ol>
      : <ul key={out.length} className="list-disc space-y-1 pl-6">{items}</ul>);
    list = null;
  };
  for (let n = 0; n < lines.length; n++) {
    const line = lines[n].trimEnd();
    if (/^\s*```/.test(line)) { // a code block, to its closing fence (or the end)
      flushPara(); flushList();
      const code: string[] = [];
      for (n++; n < lines.length && !/^\s*```/.test(lines[n]); n++) code.push(lines[n]);
      out.push(<pre key={out.length} className="overflow-x-auto rounded-lg border border-border bg-surface-2 px-3 py-2.5 font-mono text-[13px] leading-relaxed whitespace-pre-wrap break-words text-text"><code>{code.join('\n')}</code></pre>);
      continue;
    }
    const h = message ? null : /^(#{1,3})\s+(.*)$/.exec(line);
    const ul = /^\s*[-*]\s+(.*)$/.exec(line);
    const ol = /^\s*\d+[.)]\s+(.*)$/.exec(line);
    if (h) {
      flushPara(); flushList();
      const cls = h[1].length === 1 ? 'text-lg font-semibold' : h[1].length === 2 ? 'text-base font-semibold' : 'font-semibold';
      out.push(<div key={out.length} className={`${cls} mt-2 text-text`}>{inline(h[2])}</div>);
    } else if (ul || ol) {
      flushPara();
      const ordered = !!ol;
      // indented sub-points stay in the same list
      if (!list || (list.ordered !== ordered && (message || !/^\s+/.test(line)))) { flushList(); list = { ordered, items: [] }; }
      list.items.push((ul ?? ol)![1]);
    } else if (line.trim() === '') {
      flushPara(); flushList();
    } else if (!message && list && /^\s+/.test(line)) {
      list.items[list.items.length - 1] += ' ' + line.trim();
    } else {
      flushList();
      para.push(message ? line : line.trim());
    }
  }
  flushPara(); flushList();
  return <div className={message ? `space-y-2 text-sm break-words text-text ${className ?? ''}` : `space-y-3 text-[14px] text-text-2 ${className ?? ''}`}>{out}</div>;
}

// the emphasis needs a letter next to its stars: "2 * 3 * 4" stays as written
const token = /(`[^`]+`|\[[^\]]+\]\(https?:\/\/[^)\s]+\)|\*\*[^*\s](?:.*?[^*\s])?\*\*|\*[^*\s](?:[^*]*[^*\s])?\*)/g;
const tokenBare = /(`[^`]+`|\[[^\]]+\]\(https?:\/\/[^)\s]+\)|\*\*[^*\s](?:.*?[^*\s])?\*\*|\*[^*\s](?:[^*]*[^*\s])?\*|https?:\/\/[^\s<>"]+)/g;

function inline(s: string, bare?: boolean): ReactNode[] {
  return s.split(bare ? tokenBare : token).filter(Boolean).map((p, i) => {
    if (p.startsWith('`') && p.endsWith('`') && p.length > 2) return <code key={i} className="rounded bg-surface-2 px-1.5 py-0.5 font-mono text-[13px] break-all text-text">{p.slice(1, -1)}</code>;
    const link = /^\[([^\]]+)\]\((https?:\/\/[^)\s]+)\)$/.exec(p);
    if (link) return <a key={i} href={link[2]} target="_blank" rel="noopener noreferrer nofollow" className="text-primary underline underline-offset-2">{link[1]}</a>;
    if (p.startsWith('**') && p.endsWith('**') && p.length > 4) return <strong key={i} className="font-semibold text-text">{inline(p.slice(2, -2), bare)}</strong>;
    if (p.startsWith('*') && p.endsWith('*') && p.length > 2) return <em key={i}>{inline(p.slice(1, -1), bare)}</em>;
    if (bare && /^https?:\/\//.test(p)) { // a bare link; the sentence's full stop or bracket stays outside
      const trail = /[.,;:!?)]+$/.exec(p)?.[0] ?? '';
      const u = p.slice(0, p.length - trail.length);
      return <span key={i}><a href={u} target="_blank" rel="noopener noreferrer nofollow" className="break-all text-primary underline underline-offset-2">{u}</a>{trail}</span>;
    }
    return p;
  });
}
