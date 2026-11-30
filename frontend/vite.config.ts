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
    },
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    chunkSizeWarningLimit: 1000,
    rollupOptions: {
      output: {
        manualChunks(id) {
          if (!id.includes('node_modules')) return undefined;
          if (id.includes('@shikijs/')) return 'vendor-shiki';
          if (
            id.includes('streamdown') ||
            id.includes('remend') ||
            id.includes('remark-') ||
            id.includes('rehype-') ||
            id.includes('unified') ||
            id.includes('micromark') ||
            id.includes('mdast-') ||
            id.includes('hast-') ||
            id.includes('unist-') ||
            id.includes('marked')
          ) {
            return 'vendor-markdown';
          }
          if (id.includes('@xterm/')) return 'vendor-xterm';
          if (id.includes('@xyflow/') || id.includes('d3-')) return 'vendor-xyflow';
          if (id.includes('elkjs')) return 'vendor-elk';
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
