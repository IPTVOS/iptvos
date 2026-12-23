import { enableFlagEmojis } from '../lib/flags';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import '@fontsource-variable/inter';
import '../styles.css';
import { CrashGuard, installChunkReload } from '../components/CrashGuard';
import { I18nProvider } from '../lib/i18n';
import { ThemeProvider } from '../lib/theme';
import { ConfirmProvider, ToastProvider } from '../components/ui';
import { AccountApp } from './App';

// Customer area (/account) and shop (/shop) for the panel's end customers.
const queryClient = new QueryClient({ defaultOptions: { queries: { retry: 1, refetchOnWindowFocus: false } } });

installChunkReload();
createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <CrashGuard>
      <QueryClientProvider client={queryClient}>
        <ThemeProvider>
          <I18nProvider>
            <ToastProvider>
              <ConfirmProvider>
                <AccountApp />
              </ConfirmProvider>
            </ToastProvider>
          </I18nProvider>
        </ThemeProvider>
      </QueryClientProvider>
    </CrashGuard>
  </StrictMode>,
);

enableFlagEmojis();
