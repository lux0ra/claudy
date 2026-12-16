import { defineConfig } from 'vite';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { mockApiPlugin } from './mock-api';

const useMock = process.env.VITE_MOCK === '1';

export default defineConfig({
  plugins: [tailwindcss(), svelte(), ...(useMock ? [mockApiPlugin()] : [])],
  build: {
    outDir: 'dist',
    emptyOutDir: true,
    sourcemap: false,
    target: 'es2022',
  },
  server: {
    port: 5173,
    proxy: useMock
      ? undefined
      : {
          '/api': 'http://127.0.0.1:8081',
          '/raw': 'http://127.0.0.1:8081',
          '/screenshots': 'http://127.0.0.1:8081',
          '/videos': 'http://127.0.0.1:8081',
          '/upload': 'http://127.0.0.1:8081',
        },
  },
});
