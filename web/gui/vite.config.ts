import preact from '@preact/preset-vite';
import { defineConfig } from 'vite';

// The built pages are embedded in the service. Their names stay the same from
// one build to the next: the service lets nobody keep them, so there is no old
// copy to get around.
export default defineConfig({
  plugins: [preact()],
  build: {
    outDir: '../../webui/dist',
    emptyOutDir: true,
    target: 'es2022',
    modulePreload: { polyfill: false },
    rollupOptions: {
      output: { entryFileNames: 'app.js', chunkFileNames: '[name].js', assetFileNames: 'app[extname]' },
    },
  },
});
