import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import wails from '@wailsio/runtime/plugins/vite';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const bindingsDir = path.resolve(__dirname, 'bindings');
const useWailsPlugin =
  process.env.ROUTEHELM_DISABLE_WAILS_PLUGIN !== '1' &&
  fs.existsSync(path.join(bindingsDir, 'routehelm'));

const vitePort = Number(process.env.WAILS_VITE_PORT) || 9245;

export default defineConfig({
  server: {
    host: '127.0.0.1',
    port: vitePort,
    strictPort: true,
    hmr: {
      host: '127.0.0.1',
      port: vitePort,
    },
    fs: {
      allow: [path.resolve(__dirname, '..')],
    },
  },
  optimizeDeps: {
    entries: ['index.html'],
    exclude: ['@wailsio/runtime'],
    include: [
      'react',
      'react-dom',
      'react-dom/client',
      'react/jsx-runtime',
      'react/jsx-dev-runtime',
    ],
  },
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src'),
      '@bindings': bindingsDir,
      '@spec-tokens': path.resolve(__dirname, '../.spec/tokens.css'),
      'rehype-raw': path.resolve(__dirname, 'src/lib/rehype-raw-noop.ts'),
    },
  },
  esbuild: {
    legalComments: 'none',
    drop: ['debugger'],
  },
  build: {
    target: 'es2022',
    minify: 'esbuild',
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1000,
    rollupOptions: {
      output: {
        manualChunks(id) {
          const norm = id.replace(/\\/g, '/');
          if (norm.includes('vite/preload-helper') || norm.includes('commonjsHelpers')) {
            return 'vendor-core';
          }
          if (!norm.includes('/node_modules/')) return undefined;
          if (
            norm.includes('/react/') ||
            norm.includes('/react-dom/') ||
            norm.includes('/scheduler/') ||
            norm.includes('/tailwind-merge/') ||
            norm.includes('/clsx/') ||
            norm.includes('/class-variance-authority/')
          ) {
            return 'vendor-core';
          }
          if (
            norm.includes('/@shikijs/core/') ||
            norm.includes('/@shikijs/engine-javascript/') ||
            norm.includes('/@shikijs/themes/') ||
            norm.includes('/@shikijs/vscode-textmate/') ||
            norm.includes('/@shikijs/primitive/') ||
            norm.includes('/oniguruma-to-es/') ||
            norm.includes('/oniguruma-parser/') ||
            norm.includes('/regex-recursion/') ||
            /\/@shikijs\/langs\/dist\/(shellscript|json|yaml|toml|ini|diff|docker)\.mjs$/.test(norm)
          ) {
            return 'vendor-shiki';
          }
          if (norm.includes('/@shikijs/langs/')) return undefined;
          if (
            norm.includes('/streamdown/') ||
            norm.includes('/remend/') ||
            norm.includes('/remark-') ||
            norm.includes('/rehype-') ||
            norm.includes('/unified/') ||
            norm.includes('/micromark') ||
            norm.includes('/mdast-') ||
            norm.includes('/hast-') ||
            norm.includes('/unist-') ||
            norm.includes('/marked/')
          ) {
            return 'vendor-markdown';
          }
          if (norm.includes('/@xterm/')) return 'vendor-xterm';
          return undefined;
        },
      },
    },
  },
  plugins: [
    react(),
    tailwindcss(),
    ...(useWailsPlugin ? [wails('./bindings')] : []),
  ],
});
