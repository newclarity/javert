import preact from '@preact/preset-vite';
import { defineConfig } from 'wxt';

export default defineConfig({
  manifestVersion: 3,
  // What is used is imported by name, so that it is clear where it comes from.
  imports: false,
  vite: () => ({ plugins: [preact()] }),
  manifest: ({ browser }) => ({
    name: 'Javert',
    description: 'Edit your Hugo sites with Javert, which runs on this computer.',
    // There is no "key", so each browser and store gives the extension an ID of
    // its own. Nothing may count on one.
    // activeTab shows the address of a page only after the user clicks the
    // extension's button on it.
    permissions: ['storage', 'activeTab'],
    host_permissions: ['http://127.0.0.1/*'],
    action: { default_title: 'Javert' },
    // Lets Javert's own pages leave unsaved text with the extension when Javert
    // moves to another port. Firefox does not have it; there, the page asks the
    // user to copy the text.
    ...(browser !== 'firefox' && { externally_connectable: { matches: ['http://127.0.0.1/*'] } }),
  }),
});
