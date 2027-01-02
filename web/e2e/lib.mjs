// Runs Javert and Chrome for the tests in this folder. Everything is in a new
// temporary folder: Javert's own files, copies of the sites, and the browser's
// profile. The user's own are never touched.
import { execFileSync, spawn } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, openSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import net from 'node:net';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { assertSafe, copySite, safeEnv } from './safe-copy.mjs';

export const REPO = new URL('../..', import.meta.url).pathname.replace(/\/$/, '');
const CHROME = process.env.JAVERT_TEST_BROWSER ?? '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome';

export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/** What was started here. It ends with this program, also if that is interrupted. */
const children = new Map();
const mine = (child, end = () => child.kill('SIGINT')) => {
  children.set(child, end);
  child.on('exit', () => children.delete(child));
  return child;
};
process.on('exit', () => children.forEach((end) => end()));
for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
  // try.mjs has a better way to end.
  process.on(signal, () => process.listenerCount(signal) === 1 && process.exit(1));
}

/** Asks until the answer is truthy. */
export async function until(what, ask, ms = 45000) {
  let last;
  for (const end = Date.now() + ms; Date.now() < end; await sleep(25)) {
    try {
      last = await ask();
      if (last) return last;
    } catch (e) {
      last = e;
    }
  }
  throw new Error(`waited too long for: ${what}${last instanceof Error ? ` (${last.message})` : ''}`);
}

export function tempFolder() {
  const dir = realpathSync(mkdtempSync(join(tmpdir(), 'javert-e2e-')));
  return { dir, remove: () => rmSync(dir, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 }) };
}

/**
 * Copies of the test sites that were fetched. Each has a repository of its own,
 * and one in the temporary folder to push to; see safe-copy.mjs.
 */
export function copySites(temp, wanted = () => true) {
  const from = join(REPO, '.work/test-sites');
  const names = existsSync(from) ? readdirSync(from).filter((n) => !n.startsWith('.') && wanted(n)) : [];
  return names.map((name) => copySite(temp, existsSync(join(from, name, 'content')) ? join(from, name) : join(from, name, 'site'), name));
}

export function makeSite(dir, files) {
  for (const [name, text] of Object.entries(files)) {
    mkdirSync(dirname(join(dir, name)), { recursive: true });
    writeFileSync(join(dir, name), text);
  }
  return dir;
}

/**
 * A Javert with a state folder of its own. It takes only sites that cannot reach
 * anything outside the temporary folder. Only a build for tests listens to what
 * begins with JAVERT_TEST_ in more: JAVERT_TEST_OWNER answers in place of the user
 * when the computer asks for the password. No test may make the real question appear.
 */
export function javert(dir, more = {}) {
  const exe = join(dir, 'javert');
  execFileSync('go', ['build', ...(Object.keys(more).some((name) => name.startsWith('JAVERT_TEST_')) ? ['-tags', 'javerttest'] : []), '-o', exe, './cmd/javert'], { cwd: REPO, stdio: 'inherit' });
  const env = { ...safeEnv(dir), JAVERT_STATE_DIR: join(dir, 'state'), ...more };
  const log = join(dir, 'serve.log');
  const run = (...args) => {
    if (args[0] === 'site' && args[1] === 'add') assertSafe(dir, args[2]);
    return execFileSync(exe, args, { env, encoding: 'utf8' });
  };
  let child;
  let gone;
  const j = {
    run,
    /** Runs a command that takes a while. Returns how it ended. */
    runLong: (...args) => {
      const command = mine(spawn(exe, args, { env, stdio: ['ignore', 'ignore', 'inherit'] }));
      return new Promise((r) => command.on('exit', r));
    },
    port: 0,
    log: () => readFileSync(log, 'utf8'),
    code: () => run('pair').match(/^ {4}(\S+)$/m)[1],
    /** What a user sees in a terminal where only the programs in a folder can be found. script shows that its own input ended, as ^D. */
    pairInTerminal: (programs) => execFileSync('/usr/bin/script', ['-q', '/dev/null', exe, 'pair'], { env: { ...env, PATH: programs }, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] }).replaceAll('\r', '').replace(/^\^D[\b]+/, ''),
    /** more is added to the environment, from then on. */
    async start(more = {}) {
      Object.assign(env, more);
      const from = existsSync(log) ? j.log().length : 0;
      const out = openSync(log, 'a');
      child = mine(spawn(exe, ['serve'], { env, stdio: ['ignore', out, out] }));
      gone = new Promise((r) => child.on('exit', r));
      const m = await until('javert to start', () => j.log().slice(from).match(/is running at http:\/\/127\.0\.0\.1:(\d+)/));
      j.port = Number(m[1]);
    },
    async stop() {
      if (child?.exitCode === null) {
        child.kill('SIGINT');
        await gone;
      }
    },
    /** Sends a request as the extension with this origin would. */
    async send(method, path, { token, body, origin = 'chrome-extension://abcdefghijklmnopabcdefghijklmnop' } = {}) {
      const reply = await fetch(`http://127.0.0.1:${j.port}/api/v1${path}`, {
        method,
        headers: { Origin: origin, ...(token && { Authorization: `Bearer ${token}` }) },
        body: body && JSON.stringify(body),
      });
      const text = await reply.text();
      return { status: reply.status, body: text ? JSON.parse(text) : null };
    },
  };
  return j;
}

export const PORTS = Array.from({ length: 10 }, (_, i) => 47811 + i);

/** Takes the ports that are free. Programs there accept connections and say nothing. Returns how to let go. */
export async function take(ports) {
  const sockets = new Set();
  const servers = [];
  for (const port of ports) {
    const server = net.createServer((c) => {
      sockets.add(c);
      c.on('error', () => {});
    });
    const ok = await new Promise((r) => server.once('error', () => r(false)).listen(port, '127.0.0.1', () => r(true)));
    if (ok) servers.push(server);
  }
  return async () => {
    for (const c of sockets) c.destroy();
    await Promise.all(servers.map((s) => new Promise((r) => s.close(r))));
  };
}

/** Ends a process with all that it started. */
function endGroup({ pid }) {
  try {
    process.kill(-pid, 'SIGKILL');
  } catch {
    // Nothing is left of it.
  }
}

/** Chrome with a new profile, driven over a pipe. */
export async function chrome(dir, options) {
  for (let tries = 3; ; tries--) {
    const browser = launch(dir, options);
    // While it starts, Chrome makes a copy of itself, which now and then hangs.
    const answers = await Promise.race([browser.version().then(() => true, () => false), sleep(20000).then(() => false)]);
    if (answers) return browser;
    browser.end();
    if (tries === 1) throw new Error('Chrome does not start');
    console.log('     Chrome hangs, so another one is started');
  }
}

function launch(dir, { headless = true } = {}) {
  const profile = mkdtempSync(join(dir, 'profile-'));
  const child = mine(spawn(
    CHROME,
    ['--remote-debugging-pipe', '--enable-unsafe-extension-debugging', `--user-data-dir=${profile}`, '--no-first-run',
      '--no-default-browser-check', '--use-mock-keychain', '--window-size=1280,860', ...(headless ? ['--headless=new'] : []), 'about:blank'],
    // It has a group of its own, to be ended with all that it started.
    { stdio: ['ignore', 'ignore', 'ignore', 'pipe', 'pipe'], detached: true },
  ), () => endGroup(child));
  const gone = new Promise((r) => child.on('exit', r));
  const waiting = new Map();
  const listeners = [];
  let id = 0;
  let buffer = '';
  child.stdio[3].on('error', () => {});
  child.stdio[4].on('data', (data) => {
    buffer += data;
    for (let i; (i = buffer.indexOf('\0')) >= 0; ) {
      const m = JSON.parse(buffer.slice(0, i));
      buffer = buffer.slice(i + 1);
      const w = waiting.get(m.id);
      waiting.delete(m.id);
      if (w) m.error ? w.no(new Error(m.error.message)) : w.ok(m.result);
      else for (const l of listeners) l(m);
    }
  });
  const send = (method, params = {}, sessionId) =>
    new Promise((ok, no) => {
      waiting.set(++id, { ok, no });
      const n = id;
      setTimeout(() => waiting.delete(n) && no(new Error(`${method} timed out`)), 90000).unref();
      child.stdio[3].write(`${JSON.stringify({ id, method, params, sessionId })}\0`);
    });
  const targets = async () => (await send('Target.getTargets', { filter: [{}] })).targetInfos;

  /** Takes hold of a tab, a popup or a service worker. */
  const attach = async (targetId) => {
    const { sessionId: s } = await send('Target.attachToTarget', { targetId, flatten: true });
    const tab = {
      targetId,
      session: s,
      problems: [],
      send: (method, params) => send(method, params, s),
      async run(expression) {
        const r = await send('Runtime.evaluate', { expression, awaitPromise: true, returnByValue: true, userGesture: true }, s);
        if (r.exceptionDetails) throw new Error(r.exceptionDetails.exception?.description ?? r.exceptionDetails.text);
        return r.result.value;
      },
      until: (what, expression, ms) => until(what, () => tab.run(expression), ms),
      see: (text, ms) => until(`"${text}" on the page`, () => tab.run(`document.body.innerText.includes(${JSON.stringify(text)})`), ms),
      async type(text) {
        for (const key of text) await send('Input.dispatchKeyEvent', { type: 'char', text: key === '\n' ? '\r' : key }, s);
      },
      /** Presses a key that types nothing. modifiers: 4 is ⌘. */
      key: (key, modifiers = 0) => send('Input.dispatchKeyEvent', { type: 'keyDown', key, modifiers }, s),
      async screenshot(file) {
        const { data } = await send('Page.captureScreenshot', { format: 'png' }, s);
        writeFileSync(file, Buffer.from(data, 'base64'));
      },
      close: () => send('Target.closeTarget', { targetId }),
      /** Lets answer take requests whose URL matches. It returns nothing to let one through. */
      async intercept(urlPattern, answer) {
        listeners.push((m) => {
          if (m.sessionId !== s || m.method !== 'Fetch.requestPaused') return;
          const { requestId, request } = m.params;
          const data = Buffer.concat((request.postDataEntries ?? []).map((e) => Buffer.from(e.bytes ?? '', 'base64')));
          Promise.resolve(answer({ method: request.method, url: new URL(request.url), headers: request.headers, data }))
            .then((r) =>
              r
                ? send('Fetch.fulfillRequest', { requestId, responseCode: r.status, responseHeaders: Object.entries(r.headers ?? {}).map(([name, value]) => ({ name, value })),
                    body: Buffer.from(r.body ?? '').toString('base64') }, s)
                : send('Fetch.continueRequest', { requestId }, s))
            // The page may have given up on the request meanwhile.
            .catch((e) => /Invalid InterceptionId/.test(e.message) || tab.problems.push(`the mock failed: ${e.stack}`));
        });
        await send('Fetch.enable', { patterns: [{ urlPattern }] }, s);
      },
    };
    listeners.push((m) => {
      if (m.sessionId !== s) return;
      if (m.method === 'Runtime.exceptionThrown') tab.problems.push(m.params.exceptionDetails.exception?.description ?? m.params.exceptionDetails.text);
      if (m.method === 'Log.entryAdded' && m.params.entry.level === 'error') tab.problems.push(`${m.params.entry.text} ${m.params.entry.url ?? ''}`);
      if (m.method === 'Runtime.consoleAPICalled' && m.params.type === 'error') tab.problems.push(m.params.args.map((a) => a.value ?? a.description).join(' '));
    });
    await Promise.all([send('Runtime.enable', {}, s), send('Log.enable', {}, s).catch(() => {})]);
    return tab;
  };
  return {
    gone,
    send,
    targets,
    attach,
    version: async () => (await send('Browser.getVersion')).product,
    async open(url, { width = 1280, height = 860 } = {}) {
      const { targetId } = await send('Target.createTarget', { url: 'about:blank' });
      const tab = await attach(targetId);
      await tab.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: 2, mobile: false });
      await tab.send('Page.enable');
      await tab.send('Page.navigate', { url });
      // Going elsewhere before the page has read its code would lose that.
      if (/[#&]code=/.test(url)) await tab.until('the page to take its code', "location.href !== 'about:blank' && !/[#&]code=/.test(location.hash)");
      return tab;
    },
    /** Waits for a tab or worker whose URL matches. */
    find: async (type, pattern) => attach((await until(`${type} ${pattern}`, async () => (await targets()).find((t) => t.type === type && pattern.test(t.url)))).targetId),
    /** Answers the questions that a tab asks with confirm(). Returns how to stop. */
    onDialog(tab, answer) {
      const listener = (m) => {
        if (m.method === 'Page.javascriptDialogOpening' && m.sessionId === tab.session) {
          // It may have closed by itself, when its page went away.
          tab.send('Page.handleJavaScriptDialog', { accept: answer(m.params) }).catch(() => {});
        }
      };
      listeners.push(listener);
      return () => listeners.splice(listeners.indexOf(listener), 1);
    },
    loadExtension: async (path) => (await send('Extensions.loadUnpacked', { path })).id,
    end: () => endGroup(child),
    async close() {
      send('Browser.close').catch(() => {});
      if ((await Promise.race([gone, sleep(8000).then(() => 'late')])) === 'late') {
        endGroup(child);
        await gone;
      }
      endGroup(child);
    },
  };
}

/** Prints and counts what was checked. */
export function checks() {
  let failed = 0;
  return {
    check(what, ok, more = '') {
      if (!ok) failed++;
      console.log(`${ok ? 'ok  ' : 'FAIL'} ${what}${more === '' ? '' : `: ${typeof more === 'string' ? more : JSON.stringify(more)}`}`);
    },
    failed: () => failed,
  };
}
