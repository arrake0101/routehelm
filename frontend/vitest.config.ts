import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vitest/config';
import react from '@vitejs/plugin-react';

const __dirname = path.dirname(fileURLToPath(import.meta.url));

export default defineConfig({
  plugins: [react()],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src'),
      '@bindings': path.resolve(__dirname, 'bindings'),
      '@spec-tokens': path.resolve(__dirname, '../.spec/tokens.css'),
      'rehype-raw': path.resolve(__dirname, 'src/lib/rehype-raw-noop.ts'),
      'rehype-harden': path.resolve(__dirname, 'src/lib/rehype-harden-noop.ts'),
      'remark-gfm': path.resolve(__dirname, 'src/lib/remark-gfm-parse-only.ts'),
    },
  },
  test: {
    pool: 'vmThreads',
    environment: 'jsdom',
    setupFiles: ['./src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
    globals: true,
    testTimeout: 15000,
  },
});
