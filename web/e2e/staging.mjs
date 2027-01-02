// Sets up staging and publishes to it in a real Chrome, with the real service.
// The sites are made for it, and push only to repositories in the same temporary
// folder. Only what a host on the web would say is made up, and marked as such.
//   node e2e/staging.mjs [folder for screenshots]
import { execFileSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readdirSync, readFileSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { checks, chrome, javert, makeSite, sleep, tempFolder, until } from './lib.mjs';
import { commit, gitIn, makeRepository, safeEnv, writeSettings } from './safe-copy.mjs';

const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
// The computer's question is never shown: this answers it, first with "I cannot ask".
const j = javert(temp.dir, { JAVERT_TEST_OWNER: 'cannot' });
let browser;
try {
  const document = '<!doctype html><html><head><title>{{ .Title }}</title></head><body>{{ .Title }}{{ .Content }}</body></html>';
  const make = (name, more = {}) => {
    const dir = makeSite(join(temp.dir, 'sites', name), {
      'hugo.yaml': `baseURL: https://${name}.test/\ntitle: ${name}\n`,
      'layouts/all.html': document,
      'static/CNAME': `${name}.test\n`,
      'content/news/one.md': '---\ntitle: One\n---\nText.\n',
      'content/news/plans.md': '---\ntitle: Plans for spring\ndraft: true\n---\nA secret plan.\n',
      'content/news/launch.md': '---\ntitle: Launch day\ndate: 2099-01-02\n---\nA secret launch.\n',
      '.javert/config.yaml': '# Ours\npublish_grace: 2h\n',
      ...more,
    });
    return { name, dir, remote: makeRepository(temp.dir, dir) };
  };
  const made = make('made', { '.github/workflows/site.yml': 'on: push\njobs: {a: {steps: [{with: {external_repository: ann/website}}]}}\n' });
  const slow = make('slow', { 'layouts/all.html': `{{ $n := 0 }}{{ range seq 8 }}{{ range seq 300000 }}{{ $n = add $n 1 }}{{ end }}{{ end }}${document}` });
  /** A repository for staging, which is empty. */
  const bare = (name) => {
    const dir = join(temp.dir, 'remotes', `${name}.git`);
    mkdirSync(dir, { recursive: true });
    gitIn(temp.dir, dir, 'init', '-q', '--bare', '--template=', '--initial-branch=main');
    return dir;
  };
  const [first, second, third, foreign, slowly] = ['first', 'second', 'third', 'foreign', 'slowly'].map(bare);
  const files = (repo) => gitIn(temp.dir, repo, 'ls-tree', '-r', '--name-only', 'main').split('\n');
  const show = (repo, file) => gitIn(temp.dir, repo, 'show', `main:${file}`);
  const refs = (repo) => gitIn(temp.dir, repo, 'for-each-ref');
  const clone = (repo) => {
    const dir = mkdtempSync(join(temp.dir, 'clone-'));
    gitIn(temp.dir, temp.dir, 'clone', '-q', repo, dir);
    gitIn(temp.dir, dir, 'config', 'user.name', 'GitHub');
    gitIn(temp.dir, dir, 'config', 'user.email', 'noreply@example.com');
    return dir;
  };
  /** The live site: its repository, and all of its own files. Settings change on purpose. */
  const live = (s) => [refs(s.remote), gitIn(temp.dir, s.dir, 'for-each-ref'), gitIn(temp.dir, s.dir, 'status', '--porcelain', '--', '.', ':!.javert/config.yaml'), readFileSync(join(s.dir, 'static/CNAME'), 'utf8')].join('\n--\n');
  const before = live(made);
  for (const s of [made, slow]) j.run('site', 'add', s.dir, '--name', s.name);

  // Pairings outlast a restart; the GUI's own do not.
  let token;
  const api = async (method, path, body, headers = {}) => {
    const reply = await fetch(`http://127.0.0.1:${j.port}/api/v1${path}`, { method, headers: { Origin: 'chrome-extension://abcdefghijklmnopabcdefghijklmnop', Authorization: `Bearer ${token}`, ...headers }, body: body && JSON.stringify(body) });
    return { status: reply.status, body: JSON.parse((await reply.text()) || 'null'), etag: reply.headers.get('ETag') };
  };
  const ready = (s) => until(`${s.name} to load`, async () => (await api('GET', `/sites/${s.name}`)).body.state === 'ready', 60000);
  const owner = async (answer) => {
    await j.stop();
    await j.start({ JAVERT_TEST_OWNER: answer });
    for (const s of [made, slow]) await ready(s);
  };
  const staging = async (s = made) => (await api('GET', `/sites/${s.name}/staging`)).body;
  const byHand = (repository) => writeSettings(made.dir, `staging: {url: https://staging.made.test/, repository: ${repository}}\n`);
  await j.start();
  token = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body.token;
  for (const s of [made, slow]) await ready(s);
  browser = await chrome(temp.dir);
  console.log(await browser.version());

  const problems = [];
  /** Opens the screen in a new tab. hold keeps back the requests with a method until it is called. */
  const open = async (s = made, answer) => {
    const tab = await browser.open('about:blank');
    // The user's own clipboard stays as it is.
    await tab.send('Page.addScriptToEvaluateOnNewDocument', { source: 'window.copied = []; Object.defineProperty(navigator, "clipboard", { value: { writeText: async (text) => { copied.push(text); } } });' });
    if (answer) await tab.intercept(`http://127.0.0.1:${j.port}/api/v1/*`, answer);
    const { code } = (await api('POST', '/pairing-codes')).body;
    await tab.send('Page.navigate', { url: `http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/${s.name}/pages` })}` });
    await tab.see('Search titles');
    await tab.until('the link to staging', '(() => { const a = document.querySelector(".to-staging"); a?.click(); return !!a; })()');
    await tab.until('the screen', 'document.querySelector(".setup")');
    const click = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('main button')].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`);
    const fill = (name, value) => tab.run(`(() => { const i = document.querySelector('main [name=${name}]'); Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(i, ${JSON.stringify(value)}); i.dispatchEvent(new Event('input', { bubbles: true })); })()`);
    return {
      tab, click, fill,
      said: () => tab.run('document.querySelector("main").innerText'),
      value: (name) => tab.run(`document.querySelector('main [name=${name}]').value`),
      tick: (title) => tab.run(`[...document.querySelectorAll('.to-include label')].find((l) => l.innerText.includes(${JSON.stringify(title)})).querySelector('input').click()`),
      save: async (url, repository) => { await fill('url', url); await fill('repository', repository); await click('Save'); },
      /** Publishes to staging, and waits for the end. Returns how it went. */
      publish: async () => {
        const last = (await staging(s)).last_publication?.id;
        await click('Publish to staging');
        const run = await until('publishing to staging to end', async () => { const now = (await staging(s)).last_publication; return now && now.id !== last && now.state !== 'running' && now; }, 90000);
        const { body } = await api('GET', `/sites/${s.name}/publications/${run.id}`);
        await tab.see(body.message.split('\n')[0]);
        return body;
      },
      close: async () => {
        problems.push(...tab.problems.filter((p) => !/the server responded with a status of 4(00|03|09|12)/i.test(p)));
        await tab.close();
      },
    };
  };
  const shot = async (tab, name) => {
    if (!shots) return;
    const height = Math.max(860, await tab.run('document.documentElement.scrollHeight'));
    await tab.send('Emulation.setDeviceMetricsOverride', { width: 1100, height, deviceScaleFactor: 2, mobile: false });
    await tab.screenshot(join(shots, `${name}.png`));
    await tab.send('Emulation.setDeviceMetricsOverride', { width: 1280, height: 860, deviceScaleFactor: 2, mobile: false });
  };

  // Nothing is set up, and the computer cannot ask.
  let p = await open();
  let text = await p.said();
  check('without settings, the setup is open and there is no button to publish', await p.tab.run('document.querySelector(".setup").open && !document.querySelector(".staging-button")'));
  check('it says that noindex is no password, and that the repository is public', /not a password: anyone with the URL can read it/.test(text) && /must be public, so anyone can read what you publish there, including drafts you pick/.test(text));
  check('nothing can be checked or saved yet', await p.tab.run('[...document.querySelectorAll(".setup button")].filter((b) => /^(Check|Save)$/.test(b.innerText)).every((b) => b.disabled)'));
  check('a site without a domain is sent to the README', await p.tab.run('[...document.querySelectorAll("main a")].some((a) => a.innerText === "No Domain option" && a.href === "https://github.com/newclarity/javert#domain")'));
  await shot(p.tab, 'staging-setup');
  await p.fill('url', 'https://staging.made.test/');
  await p.fill('repository', 'git@github.com:Ann/made-staging.git');
  await until('the values for the DNS', async () => (await p.said()).includes('ann.github.io'));
  await p.tab.run('document.querySelectorAll(".copy button").forEach((b) => b.click())');
  const copied = await p.tab.run('copied');
  check('the CNAME’s name and target can be copied', copied.join() === 'staging.made.test,staging.made.test,ann.github.io', copied);
  const wrong = [
    ['the host of the live site', 'https://made.test/', first, 'That is the URL of the live site'],
    ['the site’s own repository', 'https://staging.made.test/', made.remote, 'That repository is used for something else'],
    ['the repository of the website, which a workflow pushes to', 'https://staging.made.test/', 'git@github.com:ann/website.git', 'That repository is used for something else'],
    ['a URL with a folder', 'https://staging.made.test/new/', first, 'That staging URL can’t be used'],
    ['a repository with a token in it', 'https://staging.made.test/', 'https://ann:token@github.com/ann/a.git', 'That repository can’t be used'],
  ];
  for (const [what, url, repository, title] of wrong) {
    await p.save(url, repository);
    await p.tab.see(title);
    check(`refused, with what was typed kept: ${what}`, (await p.value('url')) === url && (await p.value('repository')) === repository && !(await staging()).ready, await p.tab.run('document.querySelector(".setup .problem").innerText'));
    if (url.includes('/new/')) await shot(p.tab, 'staging-refused-url');
  }
  await p.save('https://staging.made.test', first);
  await p.tab.see('This computer can’t show the prompt to confirm it');
  check('a computer that cannot ask leads to the command line, and nothing is saved', (await p.said()).includes('javert staging set') && !(await staging()).ready);
  await p.close();

  // The user says no.
  await owner('no');
  let hold = null;
  const held = async ({ method, url }) => { if (hold && method === hold.method && url.pathname.endsWith('/staging')) await hold.wait; return null; };
  const holding = (method) => { let free; hold = { method, wait: new Promise((r) => { free = r; }) }; return () => { hold = null; free(); }; };
  p = await open(made, held);
  let free = holding('PUT');
  await p.save('https://Staging.made.test', first);
  await p.tab.see('Confirm on your computer');
  await shot(p.tab, 'staging-confirm');
  free();
  await p.tab.see('It was not confirmed on your computer');
  check('after a no, nothing is saved and it can be tried again', !(await staging()).ready && (await p.value('repository')) === first && readFileSync(join(made.dir, '.javert/config.yaml'), 'utf8') === '# Ours\npublish_grace: 2h\n');
  await p.close();

  // And yes.
  await owner('yes');
  p = await open(made, held);
  free = holding('GET');
  await p.save('https://Staging.made.test', first);
  await p.tab.see('You can undo it in History');
  await sleep(500);
  check('nothing can be typed until the page has the new settings', await p.tab.run('[...document.querySelectorAll(".setup form input")].every((i) => i.disabled)'));
  free();
  await p.tab.until('the fields', '!document.querySelector(".setup [name=url]").disabled');
  check('the URL is shown as it was saved', (await p.value('url')) === 'https://staging.made.test/');
  check('the rest of the settings stays', readFileSync(join(made.dir, '.javert/config.yaml'), 'utf8').startsWith('# Ours\npublish_grace: 2h\n'));
  check('the confirmed repository is remembered in the temporary folder', readFileSync(join(temp.dir, 'state/staging.json'), 'utf8').includes(first));
  await p.tab.see('Not published to staging yet');
  check('the setup stays open for the steps that are left', await p.tab.run('document.querySelector(".setup").open'));
  text = await p.said();
  check('drafts and future posts are listed with their reason, and none is picked', /Plans for spring\s+Draft/.test(text) && /Launch day\s+Future/.test(text) && (await p.tab.run('[...document.querySelectorAll(".to-include input")].every((i) => !i.checked)')));
  check('next to them it says who can read them', text.includes('Anyone with the staging URL can read them.'));
  await p.click('Check');
  await p.tab.see('The repository is empty and ready');
  check('the check knows an empty repository', /OK Repository/.test((await p.said()).replaceAll(/\s+/g, ' ')));

  const isDressed = (repo) => files(repo).filter((f) => f.endsWith('.html')).every((f) => { const page = show(repo, f); return page.includes('<meta name="robots" content="noindex">') && (page.includes('<div id="javert-staging"') || /http-equiv="?refresh/i.test(page)); });
  const secret = (repo) => files(repo).some((f) => /\.(html|xml|json)$/.test(f) && show(repo, f).includes('A secret'));
  let run = await p.publish();
  check('the first time, an empty repository gets the pages', run.state === 'done' && run.pushed && files(first).includes('news/one/index.html'), run.message);
  check('every page has the banner and noindex', files(first).filter((f) => f.endsWith('.html')).length > 3 && isDressed(first), files(first).length);
  check('without a choice, nothing of a draft or a future post is there', !secret(first) && !files(first).some((f) => /plans|launch/.test(f)));
  check('CNAME and .nojekyll are there', show(first, 'CNAME') === 'staging.made.test' && files(first).includes('.nojekyll'));
  await p.tab.see('Last published to staging');
  check('the staging site is linked', (await p.tab.run('document.querySelector("main a").href')) === 'https://staging.made.test/');
  await shot(p.tab, 'staging-first');

  // GitHub writes CNAME itself when the user enters the domain there.
  const github = clone(first);
  writeFileSync(join(github, 'CNAME'), 'staging.made.test');
  commit(temp.dir, github, 'Create CNAME');
  gitIn(temp.dir, github, 'push', '-q', 'origin', 'main');
  const theirs = gitIn(temp.dir, first, 'rev-parse', 'main');
  await p.tick('Plans for spring');
  await p.tab.see('with 1 unpublished post');
  await p.tab.run('document.querySelector(".setup").open = false');
  await shot(p.tab, 'staging-pick');
  run = await p.publish();
  check('the second time, GitHub’s own commit is no obstacle and stays in the history', run.state === 'done' && gitIn(temp.dir, first, 'merge-base', '--is-ancestor', theirs, 'main') === '' && show(first, 'CNAME') === 'staging.made.test', run.message);
  check('the draft that was picked is there, and the other post is not', show(first, 'news/plans/index.html').includes('A secret plan') && !files(first).some((f) => /launch/.test(f)) && isDressed(first));
  await shot(p.tab, 'staging-done');
  await p.tick('Plans for spring');
  await p.tick('Launch day');
  await p.publish();
  check('the next time, only what is picked then', !files(first).some((f) => /plans/.test(f)) && show(first, 'news/launch/index.html').includes('A secret launch'));
  await p.tab.run('location.hash = "#/sites/made/pages"');
  await p.tab.see('Search titles');
  await p.tab.run('document.querySelector(".to-staging").click()');
  await p.tab.see('Plans for spring');
  check('the choice is not kept for the next time, and the setup is closed', await p.tab.run('[...document.querySelectorAll(".to-include input")].every((i) => !i.checked) && !document.querySelector(".setup").open'));
  await p.publish();
  check('without a choice they are gone again', !secret(first));
  run = await p.publish();
  check('with nothing new it says so', /nothing new/.test(run.message), run.message);
  check('the live site, its repository and CNAME are as before', live(made) === before);

  // A repository that has something else in it.
  const seed = clone(foreign);
  writeFileSync(join(seed, 'README.md'), 'Mine\n');
  commit(temp.dir, seed, 'Mine');
  gitIn(temp.dir, seed, 'push', '-q', 'origin', 'main');
  const mine = refs(foreign);
  await p.tab.run('document.querySelector(".setup").open = true');
  await p.save('https://staging.made.test/', foreign);
  await p.tab.see('You can undo it in History');
  run = await p.publish();
  check('a repository with files of others is refused, and says why', run.state === 'failed' && run.reason === 'staging_refused' && refs(foreign) === mine && (await p.said()).includes('README.md') && (await p.said()).includes('Nothing was published to staging.'), run.message);
  await p.click('Check');
  await p.tab.until('the result of the check', 'document.querySelector(".found .badge.failed")');
  check('the check says so too', /Failed Repository/.test((await p.said()).replaceAll(/\s+/g, ' ')));
  await shot(p.tab, 'staging-foreign');

  // Someone else changes the settings while they are typed here.
  await p.fill('url', 'https://new.made.test/');
  byHand(second);
  await p.click('Save');
  await p.tab.see('The site’s settings were changed since you opened them');
  check('settings that were changed meanwhile are not overwritten, and what was typed stays', (await staging()).repository === second && (await p.value('url')) === 'https://new.made.test/');
  await p.close();

  // The repository is another one than the user confirmed: by hand, and by undo.
  check('an edit by hand is not confirmed', (await staging()).confirmed === false);
  p = await open(made, held);
  free = holding('POST');
  await p.click('Publish to staging');
  await p.tab.see('Confirm on your computer that Javert may push to');
  check('publishing says what to confirm then', (await p.said()).includes(second));
  await shot(p.tab, 'staging-confirm-publish');
  free();
  await p.tab.see('for the first time');
  check('after a yes it goes there', files(second).includes('news/one/index.html') && (await staging()).confirmed);
  await p.tab.run('document.querySelector(".setup").open = true');
  await p.save('https://staging.made.test/', third);
  await p.tab.see('You can undo it in History');
  await p.close();
  const change = (await api('GET', '/sites/made/changes?limit=1')).body.items[0];
  const plan = (await api('POST', '/sites/made/plans', { kind: 'undo', change: change.id })).body;
  await api('POST', '/sites/made/changes', { plan: plan.id });
  let now = await staging();
  check('undo brings back the last repository, which is not the confirmed one any more', now.repository === second && now.confirmed === false, now);
  await owner('no');
  const untouched = refs(second);
  p = await open();
  await p.click('Publish to staging');
  await p.tab.see('It was not confirmed on your computer');
  check('after a no, nothing is pushed', refs(second) === untouched && refs(third) === '');
  await shot(p.tab, 'staging-not-confirmed');
  await p.click('Try again');
  await p.tab.see('It was not confirmed on your computer');
  check('it can be tried again', true);
  await p.close();
  await owner('cannot');
  p = await open();
  await p.click('Publish to staging');
  await p.tab.see('This computer can’t show the prompt to confirm it');
  check('a computer that cannot ask pushes nothing either', (await p.said()).includes('javert staging publish') && refs(second) === untouched);
  await p.close();

  // Live and staging at the same time, which share one queue.
  await owner('yes');
  const set = await api('GET', '/sites/slow/staging');
  await api('PUT', '/sites/slow/staging', { url: 'https://staging.slow.test/', repository: slowly }, { 'If-Match': set.etag });
  await api('POST', '/sites/slow/pages', { section: 'news', fields: { title: 'Fresh', draft: false }, body: 'New.\n' });
  const tip = () => gitIn(temp.dir, slow.remote, 'rev-parse', 'main');
  const was = tip();
  p = await open(slow);
  const dialog = (say, ms) => p.tab.until(`"${say}" in the dialog`, `document.querySelector('dialog[open]')?.innerText.includes(${JSON.stringify(say)})`, ms);
  await p.click('Publish to staging');
  await p.tab.see('Building the site…');
  check('the step is shown, and the button is off meanwhile', await p.tab.run('document.querySelector(".staging-button").disabled'));
  await shot(p.tab, 'staging-running');
  await p.tab.run('document.querySelector(".publish").click()');
  await dialog('Javert is publishing to staging right now.');
  check('the live button does not show it as its own, and publishes nothing', !(await p.tab.run('document.querySelector("dialog").innerText')).includes('Building') && tip() === was);
  await shot(p.tab, 'staging-and-publish');
  await until('staging to end', async () => (await staging(slow)).last_publication?.state === 'done', 90000);
  await p.tab.run('[...document.querySelectorAll("dialog button")].find((b) => b.innerText === "Try again").click()');
  await dialog('Building the site');
  await p.tab.run('document.querySelector("dialog").close()');
  await p.click('Publish to staging');
  await p.tab.see('Javert is publishing the live site right now.');
  check('a publication of the live site is not shown as one to staging', !(await p.tab.run('document.querySelector("[aria-label=\\"Publish to staging\\"]").innerText')).includes('Building'));
  await p.tab.run('document.querySelector(".publish").click()');
  await dialog('Your host is building the site', 90000);
  check('the live site is published after that', tip() !== was && gitIn(temp.dir, slow.remote, 'ls-tree', '-r', '--name-only', 'main').includes('news/fresh'));
  await p.tab.run('document.querySelector("dialog").close()');
  await p.tab.run('document.querySelector(".setup").open = true');
  const again = await p.publish();
  check('and staging again', again.state === 'done' && files(slowly).includes('news/fresh/index.html') && isDressed(slowly), again.message);

  // What the live host would build from its repository.
  const built = clone(slow.remote);
  execFileSync('hugo', ['--quiet', '--destination', 'public'], { cwd: built, env: safeEnv(temp.dir), stdio: 'ignore' });
  const pages = readdirSync(join(built, 'public'), { recursive: true }).filter((f) => f.endsWith('.html'));
  check('no page of the live site has the banner or noindex, and its CNAME is its own', pages.length > 3 && pages.every((f) => !/noindex|javert-staging/.test(readFileSync(join(built, 'public', f), 'utf8'))) && readFileSync(join(built, 'public/CNAME'), 'utf8') === 'slow.test\n', pages.length);
  check('nor does its repository', !/javert-staging|noindex/.test(gitIn(temp.dir, slow.remote, 'ls-tree', '-r', '--name-only', 'main')));

  // One that was started before the screen was opened.
  await api('POST', '/sites/slow/pages', { section: 'news', fields: { title: 'Later', draft: false }, body: 'New.\n' });
  await api('POST', '/sites/slow/staging', {});
  const late = await open(slow);
  await late.tab.see('Building the site…');
  await late.tab.see('Pushed to the staging repository.', 90000);
  check('one that was started before is followed to its end', true);
  await late.close();
  // And by the command line, which the service knows nothing of before its end.
  await api('POST', '/sites/slow/pages', { section: 'news', fields: { title: 'Latest', draft: false }, body: 'New.\n' });
  const command = j.runLong('staging', 'publish', '--site', 'slow');
  await sleep(1000);
  await p.click('Publish to staging');
  await p.tab.see('Javert is already publishing this site from the command line');
  check('while the command line publishes, it says so', true);
  check('the command ends well', (await command) === 0 && files(slowly).includes('news/latest/index.html'));
  await p.close();
  check('the other site’s live side is still as before', live(made) === before);

  // MADE UP replies, for what only a real host can say. This tests the GUI alone.
  const reply = (body) => ({ status: 200, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  const invented = await open(made, ({ url }) => (url.pathname.endsWith('/check-staging') ? reply({ steps: [
    { step: 'repository', result: 'ok', message: 'The repository has the staging site.' },
    { step: 'pages', result: 'unknown', message: 'Javert cannot tell, as the staging site does not answer.' },
    { step: 'dns', result: 'failed', message: 'There is no DNS record for staging.made.test yet.' },
    { step: 'url', result: 'failed', message: 'The address cannot work before its DNS record does.' },
  ] }) : null));
  await invented.tab.run('document.querySelector(".setup").open = true');
  await invented.click('Check');
  await invented.tab.see('There is no DNS record');
  const results = await invented.tab.run('[...document.querySelectorAll(".found li")].map((l) => l.innerText.split("\\n")[0]).join("; ")');
  check('made up: each step’s result is shown', results === 'OK Repository; Can’t tell GitHub Pages; Failed DNS; Failed Staging URL', results);
  await shot(invented.tab, 'staging-check');
  await invented.close();
  check('nothing went wrong in the page', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type === 'page' && t.url.startsWith('http://127')) console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.body.innerText').catch(String))?.slice(0, 1800))}`);
  }
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
