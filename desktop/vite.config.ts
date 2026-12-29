import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';

const MARKDOWN_EXACT_PACKAGES = new Set([
  'react-markdown',
  'katex',
  'highlight.js',
  'lowlight',
  'devlop',
  'property-information',
  'space-separated-tokens',
  'comma-separated-tokens',
  'decode-named-character-reference',
  'character-reference-invalid',
  'parse-entities',
  'stringify-entities',
  'unified',
  'bail',
  'ccount',
  'extend',
  'trough',
  'zwitch',
  'markdown-table',
  'longest-streak',
  'trim-lines',
  'html-url-attributes',
  'inline-style-parser',
  'style-to-object',
  'escape-string-regexp',
  'is-plain-obj',
  'is-alphabetical',
  'is-alphanumerical',
  'is-decimal',
  'is-hexadecimal',
  'estree-util-is-identifier-name',
]);

const MARKDOWN_PREFIXES = [
  'remark-',
  'rehype-',
  'micromark',
  'mdast-',
  'hast-',
  'unist-',
  'vfile',
  'character-entities',
];

function getPackageName(id: string): string | null {
  const normalized = id.replace(/\\/g, '/');
  const idx = normalized.lastIndexOf('/node_modules/');
  if (idx === -1) return null;
  const sub = normalized.slice(idx + '/node_modules/'.length);
  const parts = sub.split('/');
  if (sub.startsWith('@')) {
    return parts.length >= 2 ? `${parts[0]}/${parts[1]}` : null;
  }
  return parts[0] || null;
}

function resolveManualChunk(id: string): string | undefined {
  const normalized = id.replace(/\\/g, '/');
  if (!normalized.includes('/node_modules/')) {
    const srcIdx = normalized.lastIndexOf('/src/');
    if (srcIdx !== -1) {
      const rel = normalized.slice(srcIdx + 1);
      if (rel === 'src/theme/catalog.ts' || rel === 'src/theme/applyTheme.ts') {
        return 'theme-catalog';
      }
      if (rel.startsWith('src/i18n/')) {
        return 'i18n-strings';
      }
      if (rel === 'src/lib/syntax.ts') {
        return 'syntax-highlight';
      }
      if (
        rel === 'src/lib/parsers.ts' ||
        rel === 'src/lib/wsClient.ts' ||
        rel === 'src/lib/notifications.ts'
      ) {
        return 'protocol-core';
      }
      if (rel === 'src/lib/previewModel.ts') {
        return 'preview-model';
      }
      if (
        rel === 'src/components/SettingsModal.tsx' ||
        rel === 'src/components/AccountsSection.tsx' ||
        rel === 'src/components/HostsSection.tsx' ||
        rel === 'src/components/CloudAccountSection.tsx' ||
        rel === 'src/components/LocalHostPairCard.tsx' ||
        rel.startsWith('src/components/settings/')
      ) {
        return 'settings-modal';
      }
    }
    return undefined;
  }
  const pkg = getPackageName(id);
  if (!pkg) return undefined;
  if (pkg === 'react' || pkg === 'react-dom' || pkg === 'scheduler') {
    return 'vendor-react';
  }
  if (pkg.startsWith('@xterm/')) {
    return 'vendor-xterm';
  }
  if (pkg === 'lucide-react') {
    return 'vendor-lucide';
  }
  if (pkg.startsWith('@tauri-apps/')) {
    return 'vendor-tauri';
  }
  if (MARKDOWN_EXACT_PACKAGES.has(pkg) || MARKDOWN_PREFIXES.some((prefix) => pkg.startsWith(prefix))) {
    return 'vendor-markdown';
  }
  return undefined;
}

export default defineConfig({
  plugins: [react()],
  base: './',
  clearScreen: false,
  build: {
    rollupOptions: {
      output: {
        manualChunks: resolveManualChunk,
      },
    },
  },
  server: {
    host: '127.0.0.1',
    port: 5173,
    strictPort: true,
  },
  test: {
    environment: 'jsdom',
    globals: true,
    setupFiles: ['./src/__tests__/setup.ts'],
  },
});
