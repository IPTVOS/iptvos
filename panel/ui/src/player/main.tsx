import { enableFlagEmojis } from '../lib/flags';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@fontsource-variable/inter';
import '../styles.css';
import { CrashGuard, installChunkReload } from '../components/CrashGuard';
import { I18nProvider } from '../lib/i18n';
import { ToastProvider } from '../components/ui';
import { PlayerApp } from './App';

// The web player: always dark, like a TV app.
document.documentElement.dataset.theme = 'dark';

const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } } });

installChunkReload();
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <CrashGuard>
      <QueryClientProvider client={queryClient}>
        <I18nProvider>
          <ToastProvider>
            <PlayerApp />
          </ToastProvider>
        </I18nProvider>
      </QueryClientProvider>
    </CrashGuard>
  </StrictMode>,
);

enableFlagEmojis();
