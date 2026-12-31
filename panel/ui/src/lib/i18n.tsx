import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { configureApi } from './api';
import { fillMessage, type MessageVars } from './fill';
import { setFormatLocale } from './format';

// Translations come from the server (internal/i18n/locales/*.json) so the
// API, logs, player and admin UI share one source of truth.

const LANG_KEY = 'iptvos.lang';

interface I18nValue {
  lang: string;
  supported: string[];
  ready: boolean;
  t: (key: string, vars?: Record<string, string | number>) => string;
  setLang: (lang: string) => void;
  languageName: (code: string) => string;
  /** the values every message may use (a provider inside another one takes them over) */
  globals?: MessageVars;
}

const I18nContext = createContext<I18nValue | null>(null);

/** Messages given with the page (pre-rendered pages of the sales site): no first fetch. */
export interface I18nInitial { lang: string; supported: string[]; messages: Record<string, string>;
  /** only the messages the page renders with (a pre-rendered page): the rest is fetched at the first interaction or the first missing one */
  partial?: boolean;
  /** keys the page looked up that the language does not have: looking them up again fetches nothing */
  absent?: string[] }

/**
 * fixed: one language whatever the visitor chose (the vendor panel: English).
 * globals: values every message may use without the caller passing them
 * (the sales site's {price_from}); a caller's own vars win. A provider inside
 * another one (the vendor's staff panel, fixed to English) uses the outer one's
 * globals unless it brings its own – so {tb_price} is a price there too.
 */
export function I18nProvider({ children, initial, globals: own, fixed }: { children: ReactNode; initial?: I18nInitial; globals?: MessageVars; /** always this language (no menu, nothing stored) */ fixed?: string }) {
  const outer = useContext(I18nContext);
  const globals = own ?? outer?.globals;
  const [lang, setLangState] = useState<string>(() => {
    if (fixed) return fixed;
    if (initial) return initial.lang;
    try { return localStorage.getItem(LANG_KEY) ?? ''; } catch { return ''; }
  });
  const [supported, setSupported] = useState<string[]>(initial?.supported ?? ['en']);
  const [messages, setMessages] = useState<Record<string, string>>(initial?.messages ?? {});
  const [ready, setReady] = useState(!!initial);
  const given = useRef(initial?.lang);
  const partial = useRef(!!initial?.partial);
  const absent = useRef(new Set(initial?.absent));
  const langNow = useRef(lang);
  langNow.current = lang;

  // the rest of a partial set: the page's messages stay, the others join them
  const loadRest = useCallback(() => {
    if (!partial.current) return;
    partial.current = false;
    const l = langNow.current;
    fetch(`/api/i18n?lang=${encodeURIComponent(l)}`)
      .then((r) => r.json())
      .then((data) => { if (langNow.current === l) setMessages((m) => ({ ...data.messages, ...m })); })
      .catch(() => { partial.current = true; });
  }, []);
  useEffect(() => {
    if (!partial.current) return;
    const events = ['pointerdown', 'keydown', 'touchstart', 'scroll'] as const;
    const go = () => { events.forEach((e) => window.removeEventListener(e, go)); loadRest(); };
    events.forEach((e) => window.addEventListener(e, go, { passive: true }));
    return () => events.forEach((e) => window.removeEventListener(e, go));
  }, [loadRest]);

  useEffect(() => {
    if (given.current && given.current === lang) { configureApi({ lang }); setFormatLocale(lang); return; } // came with the page
    given.current = undefined;
    partial.current = false;
    let cancelled = false;
    fetch(`/api/i18n${lang ? `?lang=${encodeURIComponent(lang)}` : ''}`)
      .then((r) => r.json())
      .then((data) => {
        if (cancelled) return;
        setFormatLocale(data.lang || lang || 'en');
        setMessages(data.messages ?? {});
        setSupported(data.supported ?? ['en']);
        configureApi({ lang: data.lang });
        document.documentElement.lang = data.lang;
        if (!lang) setLangState(data.lang);
        setReady(true);
      })
      .catch(() => setReady(true));
    return () => { cancelled = true; };
  }, [lang]);

  const setLang = useCallback((code: string) => {
    if (fixed) return;
    try { localStorage.setItem(LANG_KEY, code); } catch { /* ignore */ }
    setLangState(code);
  }, [fixed]);

  const t = useCallback(
    (key: string, vars?: Record<string, string | number>) => {
      const found = messages[key];
      if (found === undefined && partial.current && typeof window !== 'undefined' && !absent.current.has(key)) queueMicrotask(loadRest);
      // one of something: "{key}_one" where a language file has it ("1 day", not "1 days")
      const one = vars && (vars.n === 1 || vars.n === '1') ? messages[`${key}_one`] : undefined;
      return fillMessage(one ?? found ?? key, vars, globals);
    },
    [messages, globals, loadRest],
  );

  // Each language in its own name ("Deutsch", "Türkçe"), so everyone finds
  // theirs whatever language the page is in.
  const languageName = useCallback((code: string) => {
    try {
      const name = new Intl.DisplayNames([code], { type: 'language' }).of(code) ?? code;
      return name.charAt(0).toLocaleUpperCase(code) + name.slice(1);
    } catch { return code; }
  }, []);

  const value = useMemo(() => ({ lang: lang || 'en', supported, ready, t, setLang, languageName, globals }), [lang, supported, ready, t, setLang, languageName, globals]);
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n() {
  const ctx = useContext(I18nContext);
  if (!ctx) throw new Error('useI18n outside I18nProvider');
  return ctx;
}
