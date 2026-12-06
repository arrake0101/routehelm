import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import zlib from 'node:zlib';
import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import tailwindcss from '@tailwindcss/vite';
import wails from '@wailsio/runtime/plugins/vite';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const bindingsDir = path.resolve(__dirname, 'bindings');
const useWailsPlugin =
  process.env.ROUTEHELM_DISABLE_WAILS_PLUGIN !== '1' &&
  fs.existsSync(path.join(bindingsDir, 'routehelm'));

/**
 * Rewrites `import { IconA, IconB as B } from 'lucide-react'` directly to
 * `'lucide-react/dist/esm/icons/<file>.mjs'` during production builds so
 * Rollup/Vite skips opening & parsing all 2,138 unused icon modules from
 * lucide-react's barrel file.
 */
function lucideDirectImportsPlugin(): Plugin {
  let iconMap: Map<string, string> | null = null;
  function getIconMap(): Map<string, string> {
    if (iconMap) return iconMap;
    iconMap = new Map<string, string>();
    const barrelPath = path.resolve(
      __dirname,
      'node_modules/lucide-react/dist/esm/lucide-react.mjs',
    );
    if (!fs.existsSync(barrelPath)) return iconMap;
    const text = fs.readFileSync(barrelPath, 'utf8');
    const lineRe = /^export\s*\{([^}]+)\}\s*from\s*'\.\/icons\/([^']+\.mjs)';/gm;
    let m: RegExpExecArray | null;
    while ((m = lineRe.exec(text)) !== null) {
      const target = `lucide-react/dist/esm/icons/${m[2]}`;
      for (const spec of m[1].split(',')) {
        const asMatch = /default\s+as\s+([A-Za-z0-9_$]+)/.exec(spec);
        if (asMatch) {
          iconMap.set(asMatch[1], target);
        }
      }
    }
    return iconMap;
  }

  return {
    name: 'routehelm-lucide-direct-imports',
    apply: 'build',
    transform(code, id) {
      const norm = id.replace(/\\/g, '/');
      if (norm.includes('/node_modules/') || !code.includes('lucide-react')) {
        return null;
      }
      const map = getIconMap();
      if (map.size === 0) return null;
      const importRe = /import\s*\{([^}]+)\}\s*from\s*['"]lucide-react['"]\s*;?/g;
      let changed = false;
      const next = code.replace(importRe, (full, specsRaw: string) => {
        const mappedLines: string[] = [];
        const fallbackSpecs: string[] = [];
        for (const part of specsRaw.split(',')) {
          const trimmed = part.trim();
          if (!trimmed) continue;
          const m = /^([A-Za-z0-9_$]+)(?:\s+as\s+([A-Za-z0-9_$]+))?$/.exec(trimmed);
          if (!m) return full;
          const imported = m[1];
          const local = m[2] || imported;
          const target = map.get(imported);
          if (target) {
            mappedLines.push(`import ${local} from '${target}';`);
          } else {
            fallbackSpecs.push(trimmed);
          }
        }
        if (mappedLines.length === 0) return full;
        changed = true;
        if (fallbackSpecs.length > 0) {
          mappedLines.push(`import { ${fallbackSpecs.join(', ')} } from 'lucide-react';`);
        }
        return mappedLines.join('\n');
      });
      return changed ? { code: next, map: null } : null;
    },
  };
}

const vitePort = Number(process.env.WAILS_VITE_PORT) || 9245;

function emitPackedEmbedBundlePlugin(): Plugin {
  let isProd = false;
  return {
    name: 'routehelm-pack-embed-bundle',
    apply: 'build',
    configResolved(config) {
      isProd = config.mode === 'production';
    },
    closeBundle() {
      if (!isProd) return;
      const distDir = path.resolve(__dirname, 'dist');
      if (!fs.existsSync(distDir)) return;
      const entries: Array<{ rel: string; data: Buffer }> = [];
      const walk = (dir: string) => {
        for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
          const full = path.join(dir, ent.name);
          if (ent.isDirectory()) walk(full);
          else {
            const rel = 'frontend/dist/' + path.relative(distDir, full).replace(/\\/g, '/');
            entries.push({ rel, data: fs.readFileSync(full) });
          }
        }
      };
      walk(distDir);
      entries.sort((a, b) => (a.rel < b.rel ? -1 : a.rel > b.rel ? 1 : 0));
      const parts: Buffer[] = [Buffer.from('RHPK', 'ascii')];
      for (const e of entries) {
        const nameBuf = Buffer.from(e.rel, 'utf8');
        const nameLen = Buffer.allocUnsafe(4);
        nameLen.writeUInt32BE(nameBuf.length, 0);
        const dataLen = Buffer.allocUnsafe(4);
        dataLen.writeUInt32BE(e.data.length, 0);
        parts.push(nameLen, nameBuf, dataLen, e.data);
      }
      const gz = zlib.gzipSync(Buffer.concat(parts), { level: 9 });
      const outDir = path.resolve(__dirname, 'dist-embed');
      fs.mkdirSync(outDir, { recursive: true });
      fs.writeFileSync(path.join(outDir, 'assets.rhpack.gz'), gz);
    },
  };
}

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
      'rehype-harden': path.resolve(__dirname, 'src/lib/rehype-harden-noop.ts'),
      'remark-gfm': path.resolve(__dirname, 'src/lib/remark-gfm-parse-only.ts'),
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
    reportCompressedSize: false,
    chunkSizeWarningLimit: 1000,
    rollupOptions: {
      output: {
        manualChunks(id) {
          const norm = id.replace(/\\/g, '/');
          if (norm.endsWith('/src/lib/locales/zh-CN.ts')) {
            return 'locale-zh-CN';
          }
          if (norm.includes('vite/preload-helper') || norm.includes('commonjsHelpers')) {
            return 'vendor-core';
          }
          if (!norm.includes('/node_modules/')) return undefined;
          if (
            norm.includes('/@base-ui/') ||
            norm.includes('/@floating-ui/') ||
            norm.includes('/tabbable/')
          ) {
            return 'vendor-ui';
          }
          if (
            norm.includes('/react/') ||
            norm.includes('/react-dom/') ||
            norm.includes('/scheduler/') ||
            norm.includes('/use-sync-external-store/') ||
            norm.includes('/tailwind-merge/') ||
            norm.includes('/clsx/') ||
            norm.includes('/class-variance-authority/')
          ) {
            return 'vendor-core';
          }
          if (
            norm.includes('/lucide-react/')
          ) {
            return 'vendor-icons';
          }
          if (
            norm.includes('/hast-util-to-html/') ||
            norm.includes('/hast-util-whitespace/') ||
            norm.includes('/property-information/') ||
            norm.includes('/stringify-entities/') ||
            norm.includes('/html-void-elements/') ||
            norm.includes('/comma-separated-tokens/') ||
            norm.includes('/space-separated-tokens/') ||
            norm.includes('/character-entities') ||
            norm.includes('/ccount/') ||
            norm.includes('/zwitch/')
          ) {
            return 'vendor-hast';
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
            norm.includes('/regex/') ||
            norm.includes('/regex-utilities/') ||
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
            norm.includes('/marked/') ||
            norm.includes('/vfile/')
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
    lucideDirectImportsPlugin(),
    tailwindcss(),
    ...(useWailsPlugin ? [wails('./bindings')] : []),
    emitPackedEmbedBundlePlugin(),
  ],
});
