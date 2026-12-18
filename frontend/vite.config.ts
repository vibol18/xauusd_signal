import { fileURLToPath, URL } from 'node:url';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const port = Number(process.env.VITE_PORT || 5173);
const apiTarget = process.env.VITE_PROXY_TARGET || 'http://localhost:8088';
const wsTarget = process.env.VITE_WS_PROXY_TARGET || 'ws://localhost:8088';
const buildStamp = process.env.VITE_BUILD_STAMP || `1.0.0@${new Date().toISOString()}`;

export default defineConfig({
  plugins: [react()],
  define: {
    __UI_BUILD_STAMP__: JSON.stringify(buildStamp),
  },
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url)),
    },
  },
  server: {
    host: true,
    port,
    strictPort: true,
    watch: {
      usePolling: true,
      interval: 300,
    },
    hmr: {
      clientPort: port,
    },
    proxy: {
      '/api': apiTarget,
      '/ws': { target: wsTarget, ws: true },
    },
  },
  build: {
    sourcemap: false,
    chunkSizeWarningLimit: 900,
  },
});
