import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

export default defineConfig(({ mode }) => ({
  plugins: [react()],
  server: { host: '127.0.0.1', port: 1420, strictPort: true },
  build: mode === 'web'
    ? { outDir: 'dist-web', assetsInlineLimit: 0, rollupOptions: { input: 'web.html' } }
    : { rollupOptions: { input: ['index.html', 'tray.html'] } },
}));
