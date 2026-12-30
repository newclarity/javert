import preact from '@preact/preset-vite';
import { defineConfig } from 'wxt';

export default defineConfig({
  manifestVersion: 3,
  // What is used is imported by name, so that it is clear where it comes from.
  imports: false,
  vite: () => ({ plugins: [preact()] }),
  manifest: {
    name: 'Javert',
    description: 'Edit your Hugo sites with Javert, which runs on this computer.',
    // There is no "key", so each browser and store gives the extension an ID of
    // its own. Nothing may count on one.
    // activeTab shows the address of a page only after the user clicks the
    // extension's button on it.
    permissions: ['storage', 'activeTab'],
    host_permissions: ['http://127.0.0.1/*'],
    action: { default_title: 'Javert' },
  },
});
