import { browser } from 'wxt/browser';
import { defineBackground } from 'wxt/utils/define-background';
import { connect, isPaired, pair, unpair } from '../src/connection';
import { find, placeOf } from '../src/edit';
import { failureOf, type Answer, type Request, type Status } from '../src/messages';
import { answerPage, openGUI, type PageRequest } from '../src/tabs';

async function status(): Promise<Status> {
  if (!(await isPaired())) return { paired: false, problem: null };
  try {
    await connect();
    return { paired: true, problem: null };
  } catch (e) {
    return { paired: true, problem: failureOf(e) };
  }
}

async function handle(request: Request): Promise<Answer> {
  try {
    switch (request.do) {
      case 'status':
        break;
      case 'pair':
        await pair(request.code, request.name);
        break;
      case 'open':
        await openGUI();
        return { ok: true, status: { paired: true, problem: null } };
      case 'edit': {
        const all = await find(await connect(), request.url);
        const found = request.site === undefined ? all : all.filter((f) => f.site === request.site);
        if (found.length > 1) return { ok: true, status: { paired: true, problem: null }, choices: found.map((f) => f.site) };
        await openGUI(placeOf(found[0] ?? all[0]!, request.url));
        return { ok: true, status: { paired: true, problem: null } };
      }
      case 'unpair':
        await unpair();
        break;
    }
    return { ok: true, status: await status() };
  } catch (e) {
    return { ok: false, failure: failureOf(e) };
  }
}

export default defineBackground(() => {
  // Not every browser can keep the token from content scripts. The extension
  // has none, so this only guards against one that is added later.
  void browser.storage.local.setAccessLevel?.({ accessLevel: 'TRUSTED_CONTEXTS' })?.catch(() => {});

  browser.runtime.onMessage.addListener((request: Request, sender, reply: (answer: Answer) => void) => {
    // Only the extension's own pages may ask.
    if (sender.id !== browser.runtime.id) return false;
    void handle(request).then(reply);
    // The answer comes later. Not every browser takes a promise here.
    return true;
  });

  // Not every browser lets a page do this.
  browser.runtime.onMessageExternal?.addListener((request: PageRequest, sender, reply: (answer: unknown) => void) => {
    const from = sender.url ? new URL(sender.url) : null;
    if (!from || from.hostname !== '127.0.0.1' || sender.frameId !== 0) return false;
    void answerPage(request, sender.tab?.id, from.origin).then(reply, () => reply(null));
    return true;
  });

  browser.runtime.onInstalled.addListener(({ reason }) => {
    if (reason === 'install') void browser.tabs.create({ url: browser.runtime.getURL('/pair.html') });
  });
});
