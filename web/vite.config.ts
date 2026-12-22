import path from 'node:path'
import tailwindcss from '@tailwindcss/vite'
import react from '@vitejs/plugin-react'
import { defineConfig } from 'vitest/config'

export default defineConfig({
  plugins: [react(), tailwindcss()],
  resolve: {
    alias: [
      // Monaco carries its own, older copy of DOMPurify; the package gets the security fixes.
      { find: /^\.\/dompurify\/dompurify\.js$/, replacement: path.resolve(import.meta.dirname, './node_modules/dompurify/dist/purify.es.mjs') },
      { find: '@', replacement: path.resolve(import.meta.dirname, './src') },
      // Deep imports into Monaco's ESM build (the package exports map hides them).
      { find: /^monaco-esm\//, replacement: path.resolve(import.meta.dirname, './node_modules/monaco-editor/esm') + '/' },
    ],
  },
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
  },
  server: {
    proxy: { '/api': 'http://127.0.0.1:8080' },
  },
  test: {
    environment: 'jsdom',
    globals: true,
    include: ['src/**/*.test.{ts,tsx}'],
    testTimeout: 20_000,
    setupFiles: ['./src/test/setup.ts'],
  },
})
