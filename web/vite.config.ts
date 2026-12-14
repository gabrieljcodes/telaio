import fs from 'node:fs';
import path from 'node:path';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import { defineConfig, type Plugin } from 'vitest/config';

function preserveKeepSentinel(): Plugin {
  return {
    name: 'preserve-dist-keep-sentinel',
    closeBundle() {
      const distDir = path.resolve(__dirname, 'dist');
      fs.mkdirSync(distDir, { recursive: true });
      fs.writeFileSync(path.join(distDir, 'keep.txt'), 'sentinel\n', 'utf8');
    },
  };
}

export default defineConfig({
  plugins: [react(), tailwindcss(), preserveKeepSentinel()],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    target: 'es2022',
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:7860',
        changeOrigin: true,
      },
    },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/testSetup.ts'],
    testTimeout: 30000,
    hookTimeout: 30000,
  },
});
