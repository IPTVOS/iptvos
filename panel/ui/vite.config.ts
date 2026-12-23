import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';

// The UI is embedded into the Go binary (internal/web/admin_dist); its files
// are served under /static. `npm run dev` proxies the API to a
// locally running stack on :8080.
export default defineConfig({
  base: '/static/',
  plugins: [react(), tailwindcss()],
  build: {
    license: { fileName: 'ui-licenses.json' },
    outDir: '../internal/web/admin_dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 800,
    // Three pages: the admin panel (/admin), the web player (/) and the
    // customer area + shop (/account, /shop).
    rollupOptions: { input: { admin: 'index.html', player: 'player.html', account: 'account.html' } },
  },
  server: {
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
});
