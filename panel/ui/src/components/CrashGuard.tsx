import { Component, type ReactNode } from 'react';

// CrashGuard: never a white page. A part of the app that can not be loaded
// after an update (the page still points at the files of the version before)
// reloads the page once; any other error shows a short message with a reload
// button instead of an empty screen. Self-contained – no i18n, no providers.

const RELOADED = 'iptvos-chunk-reload';

const isChunkError = (e: unknown) =>
  /dynamically imported module|Importing a module script failed|error loading dynamically|Failed to fetch|ChunkLoadError|Unable to preload/i.test(String((e as Error)?.message ?? e));

/** Reloads the page once for a missing file of an older version; false when it just did. */
function reloadOnce(): boolean {
  try {
    const last = Number(sessionStorage.getItem(RELOADED) || 0);
    if (Date.now() - last < 30_000) return false;
    sessionStorage.setItem(RELOADED, String(Date.now()));
  } catch { /* no storage: reload anyway, the browser's own guard is the next load */ }
  window.location.reload();
  return true;
}

/** Vite's own signal for a module that failed to preload. */
export function installChunkReload() {
  window.addEventListener('vite:preloadError', (ev) => {
    if (reloadOnce()) ev.preventDefault();
  });
}

const TEXT: Record<string, [string, string, string]> = {
  en: ['Something went wrong', 'This page could not be shown. Reloading usually helps.', 'Reload'],
  tr: ['Bir şeyler ters gitti', 'Bu sayfa gösterilemedi. Yeniden yüklemek genelde işe yarar.', 'Yeniden yükle'],
  de: ['Etwas ist schiefgelaufen', 'Diese Seite konnte nicht angezeigt werden. Neu laden hilft meistens.', 'Neu laden'],
  fr: ['Un problème est survenu', "Cette page n'a pas pu s'afficher. Recharger aide généralement.", 'Recharger'],
  es: ['Algo salió mal', 'No se pudo mostrar esta página. Recargar suele ayudar.', 'Recargar'],
};

export class CrashGuard extends Component<{ children: ReactNode }, { error: unknown }> {
  state = { error: null as unknown };

  static getDerivedStateFromError(error: unknown) {
    return { error };
  }

  componentDidCatch(error: unknown) {
    if (isChunkError(error)) reloadOnce();
    console.error(error);
  }

  render() {
    if (!this.state.error) return this.props.children;
    const lang = (document.documentElement.lang || navigator.language || 'en').slice(0, 2);
    const [title, text, button] = TEXT[lang] ?? TEXT.en;
    return (
      <div role="alert" className="grid min-h-screen place-items-center bg-bg p-6 text-text">
        <div className="max-w-sm text-center">
          <p className="text-lg font-semibold">{title}</p>
          <p className="mt-1 text-sm text-text-2">{text}</p>
          <button type="button" onClick={() => window.location.reload()}
            className="mt-4 rounded-lg bg-primary px-4 py-2 text-sm font-medium text-primary-fg hover:opacity-90">{button}</button>
          <p className="mt-4 break-words text-xs text-text-2/70">{String((this.state.error as Error)?.message ?? this.state.error).slice(0, 200)}</p>
        </div>
      </div>
    );
  }
}
