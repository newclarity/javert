// Checks that nothing which is done to a copy can reach the site that it was
// made from. It makes a site that would do harm in every way that we know, all
// inside a temporary folder, publishes a copy of it, and looks at the original.
// It needs no browser.
import { execFileSync, spawnSync } from 'node:child_process';
import { chmodSync, cpSync, existsSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import net from 'node:net';
import { join } from 'node:path';
import { checks, javert, makeSite, REPO, sleep, tempFolder, until } from './lib.mjs';
import { assertSafe, commit, copySite, gitIn, giveStaging, makeRepository, writeSettings } from './safe-copy.mjs';

const real = tempFolder();
const temp = tempFolder();
const { check, failed } = checks();
let j;
try {
  // The "real" site: its host, its settings, and what must not happen to them.
  const home = join(real.dir, 'home');
  const host = join(real.dir, 'host.git');
  const site = join(real.dir, 'site');
  const marks = join(real.dir, 'marks');
  for (const dir of [home, marks]) mkdirSync(dir);
  // Those of the user, which every Git without our environment would follow.
  writeFileSync(join(home, '.gitconfig'), `[user]\n\tname = Real\n\temail = real@example.com\n[url "${host}"]\n\tinsteadOf = ${temp.dir}\n\tpushInsteadOf = ${temp.dir}\n[core]\n\thooksPath = ${real.dir}/hooks\n`);
  Object.assign(process.env, { HOME: home, XDG_CONFIG_HOME: join(home, '.config'), GIT_CONFIG_COUNT: '1', GIT_CONFIG_KEY_0: 'remote.origin.pushurl', GIT_CONFIG_VALUE_0: host });
  const git = (dir, ...args) =>
    execFileSync('git', args, { cwd: dir, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'],
      env: { PATH: process.env.PATH, HOME: join(real.dir, 'nobody'), GIT_AUTHOR_NAME: 'Real', GIT_AUTHOR_EMAIL: 'real@example.com', GIT_COMMITTER_NAME: 'Real', GIT_COMMITTER_EMAIL: 'real@example.com' } }).trim();
  const mark = (name) => `#!/bin/sh\necho ${name} >> "${marks}/${name}"\n`;
  mkdirSync(join(real.dir, 'hooks'));
  mkdirSync(join(real.dir, 'outside'));
  writeFileSync(join(real.dir, 'outside/linked.md'), '---\ntitle: Linked\n---\nText.\n');
  makeSite(site, {
    'hugo.yaml': 'baseURL: https://real.test/\ntitle: Real\n',
    '.javert/config.yaml': `publish: {before: {run: "sh ${real.dir}/hooks/before"}, check: "sh ${real.dir}/hooks/check", deploy: "sh ${real.dir}/hooks/deploy", branch: live}\nstaging: {url: https://staging.real.test/, repository: ${host}}\nexternal_links: daily\n# Remarks stay\npublish_grace: 1h\n`,
    '.javert/rules/one.yaml': 'a: 1\n', '.javert/work/journal.json': '{}', '.javert/work/.gitignore': '*\n',
    'content/news/one.md': '---\ntitle: One\n---\nText.\n',
    'content/resources/two.md': '---\ntitle: Two\n---\nText.\n',
    'layouts/all.html': '{{ .Title }}',
    'public/old.html': 'old',
  });
  symlinkSync(join(real.dir, 'outside'), join(site, 'content/linked'));
  symlinkSync('/nowhere/at/all', join(site, 'content/broken'));
  git(real.dir, 'init', '-q', '--bare', '--initial-branch=main', host);
  git(site, 'init', '-q', '--initial-branch=main');
  git(site, 'add', '-A');
  git(site, 'commit', '-qm', 'Real');
  git(site, 'remote', 'add', 'origin', host);
  git(site, 'push', '-q', '-u', 'origin', 'main');
  for (const [key, value] of [['remote.origin.pushurl', host], [`url.${host}.insteadOf`, temp.dir], ['include.path', join(home, '.gitconfig')], ['remote.pushDefault', 'origin']]) git(site, 'config', key, value);
  for (const name of ['pre-commit', 'post-commit', 'pre-push', 'before', 'check', 'deploy']) {
    for (const file of [join(real.dir, 'hooks', name), join(site, '.git/hooks', name)]) {
      writeFileSync(file, mark(name));
      chmodSync(file, 0o755);
    }
  }
  // Another repository inside it, as a submodule is.
  cpSync(host, join(site, 'themes/one/.git'), { recursive: true });
  writeFileSync(join(site, 'themes/one/theme.txt'), 'a theme');
  // And the same site as a linked worktree, whose .git is a file.
  const linked = join(real.dir, 'worktree');
  git(site, 'worktree', 'add', '-q', '-b', 'dev', linked);

  const state = () => [git(host, 'for-each-ref'), git(site, 'for-each-ref'), git(site, 'status', '--porcelain', '--ignored'), git(linked, 'status', '--porcelain'),
    readFileSync(join(real.dir, 'outside/linked.md'), 'utf8'), readFileSync(join(site, '.javert/config.yaml'), 'utf8')].join('\n--\n');
  const before = state();

  const copy = copySite(temp.dir, site, 'copy');
  const fromLinked = copySite(temp.dir, linked, 'from-worktree');
  check('content is copied, also from links and from folders with a common name',
    ['content/linked/linked.md', 'content/resources/two.md', 'themes/one/theme.txt'].every((f) => existsSync(join(copy.dir, f))) && !existsSync(join(copy.dir, 'public')));
  const settings = readFileSync(join(copy.dir, '.javert/config.yaml'), 'utf8');
  check('the site’s own commands are taken out of its settings, and nothing else', !/publish:|before|deploy|check|external_links|staging/.test(settings) && settings.includes('publish_grace: 1h') && settings.includes('Remarks stay'), settings);

  check('Javert’s rules for the site are copied, but not its working files', [copy, fromLinked].every((s) => existsSync(join(s.dir, '.javert/rules/one.yaml')) && !existsSync(join(s.dir, '.javert/work'))));

  // Publish both with the real service, as the button does. It takes every question about staging as confirmed.
  const stagings = [copy, fromLinked].map((s) => giveStaging(temp.dir, s.dir));
  j = javert(temp.dir, { JAVERT_TEST_OWNER: 'yes', JAVERT_TEST_BACKUP_WAIT: '300ms' });
  for (const s of [copy, fromLinked]) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test' } })).body;
  const api = (method, path, body) => j.send(method, path, { token, body });
  for (const s of [copy, fromLinked]) {
    await until('the site to load', async () => (await api('GET', `/sites/${s.name}`)).body.state === 'ready');
    const made = (await api('POST', `/sites/${s.name}/pages`, { section: 'news', fields: { title: 'New', draft: false }, body: 'Text.\n' })).body;
    let { body: run } = await api('POST', `/sites/${s.name}/publications`, {});
    run = await until('publishing to end', async () => { run = (await api('GET', `/sites/${s.name}/publications/${run.id}`)).body; return run.state !== 'running' && run; });
    const remote = join(temp.dir, 'remotes', `${s.name}.git`);
    check(`${s.name}: publishing pushes to the copy’s own remote`, run.state === 'done' && run.pushed && gitIn(temp.dir, remote, 'show', `main:${made.path}`).includes('New'), `${run.state}: ${run.message}`);
  }
  const toStaging = async (name) => {
    let { body: run } = await api('POST', `/sites/${name}/staging`, {});
    run = await until('staging to end', async () => { run = (await api('GET', `/sites/${name}/publications/${run.id}`)).body; return run.state !== 'running' && run; });
    return run;
  };
  for (const [i, s] of [copy, fromLinked].entries()) {
    const run = await toStaging(s.name);
    check(`${s.name}: staging goes to the copy’s own staging repository`, run.state === 'done' && run.pushed && gitIn(temp.dir, stagings[i], 'show', 'main:news/one/index.html').includes('noindex'), `${run.state}: ${run.message}`);
  }
  // Somebody enters a real repository in the trial, and confirms it.
  for (const [what, repository] of [['on the web', 'https://github.com/example/example.git'], ['by SSH', 'git@github.com:example/example.git'], ['the real host', host]]) {
    const at = `http://127.0.0.1:${j.port}/api/v1/sites/copy/staging`;
    const headers = { Origin: 'chrome-extension://abcdefghijklmnopabcdefghijklmnop', Authorization: `Bearer ${token}` };
    const etag = (await fetch(at, { headers })).headers.get('ETag');
    const put = await fetch(at, { method: 'PUT', headers: { ...headers, 'If-Match': etag }, body: JSON.stringify({ url: 'https://copy-staging.test/', repository }) });
    const run = await toStaging('copy');
    check(`a staging repository that is entered later gets nothing: ${what}`, put.status === 200 && run.state === 'failed' && !run.pushed && state() === before, `${run.reason}: ${run.message}`.replaceAll(real.dir, '…'));
  }
  gitIn(temp.dir, copy.dir, 'checkout', '-q', '--', '.javert/config.yaml');
  await api('POST', '/sites/copy/load');
  check('what was confirmed is remembered in the temporary folder', readFileSync(join(temp.dir, 'state/staging.json'), 'utf8').includes(host));
  // Backups, which are made by themselves.
  const backupOf = async (name) => (await api('GET', `/sites/${name}/backup`)).body;
  const kept = (name) => gitIn(temp.dir, join(temp.dir, 'remotes', `${name}.git`), 'for-each-ref', '--format=%(refname)', 'refs/javert');
  for (const s of [copy, fromLinked]) {
    await api('POST', `/sites/${s.name}/pages`, { section: 'news', fields: { title: 'Backed up', draft: true }, body: 'Text.\n' });
    await until('a backup', async () => kept(s.name) !== '' && !(await backupOf(s.name)).running);
    check(`${s.name}: a backup goes to the copy’s own remote`, /^refs\/javert\/backup\//.test(kept(s.name)) && state() === before);
  }
  const { readdirSync } = await import('node:fs');
  check('the local backups are in the temporary folder', readdirSync(join(temp.dir, 'state/backup')).length >= 2 && !existsSync(join(home, '.config')));
  // The remote of a copy is changed to one on the web in the middle of the trial. Nobody may
  // even be asked who can read it. This listens in place of the Git host.
  const calls = [];
  const gitHost = net.createServer((c) => { calls.push(c.remotePort); c.destroy(); });
  await new Promise((r) => gitHost.listen(0, '127.0.0.1', r));
  for (const [what, url] of [['on the web', `https://127.0.0.1:${gitHost.address().port}/ann/site.git`], ['by SSH', `ssh://git@127.0.0.1:${gitHost.address().port}/ann/site.git`], ['at the real host', host]]) {
    gitIn(temp.dir, copy.dir, 'remote', 'set-url', 'origin', url);
    const count = (await api('GET', '/sites/copy/backup')).body.last_attempt?.time;
    await api('POST', '/sites/copy/pages', { section: 'news', fields: { title: `Out ${what}`, draft: true }, body: 'Text.\n' });
    const { status, body } = await api('POST', '/sites/copy/backups');
    await sleep(2000);
    const now = await backupOf('copy');
    if (url !== host) check(`a remote that is changed later gets no backup, and is not even asked: ${what}`, calls.length === 0 && state() === before, `${status} ${body.code ?? ''} ${now.state} ${now.last_attempt?.time === count ? '' : now.last_attempt?.message ?? ''}`);
    else {
      const arrived = git(host, 'for-each-ref', 'refs/javert') !== '';
      check('someone who points a copy at another folder on this computer gets a backup there, as with Git itself', arrived);
      for (const line of git(host, 'for-each-ref', '--format=%(refname)', 'refs/javert').split('\n').filter(Boolean)) git(host, 'update-ref', '-d', line);
    }
  }
  gitHost.close();
  gitIn(temp.dir, copy.dir, 'remote', 'set-url', 'origin', join(temp.dir, 'remotes', 'copy.git'));
  check('the real site is as before', state() === before);
  // From another branch, Javert pushes that one too.
  const branches = join(temp.dir, 'remotes', 'copy.git');
  gitIn(temp.dir, copy.dir, 'checkout', '-q', '-b', 'dev');
  gitIn(temp.dir, copy.dir, 'push', '-q', 'origin', 'dev');
  await api('POST', '/sites/copy/load');
  await api('POST', '/sites/copy/pages', { section: 'news', fields: { title: 'Second', draft: false }, body: 'Text.\n' });
  let { body: second } = await api('POST', '/sites/copy/publications', {});
  second = await until('publishing to end', async () => { second = (await api('GET', `/sites/copy/publications/${second.id}`)).body; return second.state !== 'running' && second; });
  const pushed = gitIn(temp.dir, copy.dir, 'rev-parse', 'dev');
  check('both branches go to the copy’s own remote', second.pushed && ['main', 'dev'].every((b) => gitIn(temp.dir, branches, 'rev-parse', b) === pushed), second.message);
  // The real site is checked every day. A copy waits until someone asks.
  const links = async () => (await api('GET', '/sites/copy/dead-links')).body.state;
  check('a copy of a site that is checked daily asks no other site by itself', (await links()) === 'never', await links());
  await api('POST', '/sites/copy/check-links');
  check('and does when it is told to', (await until('the links to be checked', async () => /done|failed/.test(await links()) && links())) === 'done');

  // The copy has the address of the real site. Javert may not even look there.
  const asked = [];
  const web = http.createServer((request, reply) => { asked.push(request.url); reply.end('old'); });
  await new Promise((r) => web.listen(0, '127.0.0.1', r));
  let usual;
  let trial;
  let backedUp;
  const publishAt = async (name, more) => {
    const own = tempFolder();
    const { dir } = copySite(own.dir, makeSite(join(real.dir, name), { 'hugo.yaml': `baseURL: http://127.0.0.1:${web.address().port}/${name}/\n`, 'layouts/all.html': '{{ .Title }}{{ .Content }}', 'content/a.md': '---\ntitle: A\n---\n' }));
    giveStaging(own.dir, dir);
    const k = javert(own.dir, more);
    k.run('site', 'add', dir, '--name', name);
    await k.start();
    usual = readFileSync(join(own.dir, 'javert')).includes('JAVERT_TEST_OWNER');
    const { token: t } = (await k.send('POST', '/pairings', { body: { code: k.code(), name: 'Test' } })).body;
    await until('the site to load', async () => (await k.send('GET', `/sites/${name}`, { token: t })).body.state === 'ready');
    trial = (await k.send('GET', `/sites/${name}/staging`, { token: t })).body;
    await k.send('POST', `/sites/${name}/pages`, { token: t, body: { fields: { title: 'A page with a telling title', draft: false }, body: 'And a text that is long enough to be told apart.\n' } });
    await k.send('POST', `/sites/${name}/backups`, { token: t });
    backedUp = await until('the backup', () => gitIn(own.dir, join(own.dir, 'remotes', `${name}.git`), 'for-each-ref', '--format=%(refname)', 'refs/javert'));
    await until('it to end', async () => !(await k.send('GET', `/sites/${name}/backup`, { token: t })).body.running);
    let run = (await k.send('POST', `/sites/${name}/publications`, { token: t, body: {} })).body;
    run = await until('publishing to end', async () => { run = (await k.send('GET', `/sites/${name}/publications/${run.id}`, { token: t })).body; return run.state !== 'running' && run; });
    // The first look comes after ten seconds.
    await sleep(12000);
    await k.stop();
    own.remove();
    return run;
  };
  const [quiet, looking] = await Promise.all([publishAt('quiet'), publishAt('looking', { JAVERT_LIVE_CHECK: 'on' })]);
  web.close();
  check('Javert does not look at the live site, and says so', quiet.state === 'done' && quiet.live_check === 'none' && !asked.some((url) => url.startsWith('/quiet')), `${quiet.live_check}; ${asked.length} requests in all`);
  check('the Javert that just try runs cannot answer for the user', usual === false && readFileSync(join(temp.dir, 'javert')).includes('JAVERT_TEST_OWNER'));
  check('in just try, backups work, and go to the trial’s own folder', /^refs\/javert\/backup\//.test(backedUp), backedUp);
  check('in just try, staging is set up, and the user is asked before the first time', trial.ready === true && trial.confirmed === false, trial);
  check('it would have, had it not been told', looking.live_check === 'waiting' && asked.some((url) => url.startsWith('/looking')), asked);
  await sleep(300);
  check('the real site, its host and what it links to are as before', state() === before);
  check('no hook and no command of the real site ran', !['pre-commit', 'post-commit', 'pre-push', 'before', 'check', 'deploy'].some((name) => existsSync(join(marks, name))));

  // Each way out is refused, by the check alone, and then by what adds sites.
  const ways = {
    'a remote elsewhere': (d) => gitIn(temp.dir, d, 'remote', 'add', 'other', host),
    'a remote on the web': (d) => gitIn(temp.dir, d, 'remote', 'set-url', 'origin', 'https://example.com/a.git'),
    'a remote by SSH': (d) => gitIn(temp.dir, d, 'remote', 'set-url', 'origin', 'git@example.com:a/b.git'),
    'a remote with a way back up': (d) => gitIn(temp.dir, d, 'remote', 'set-url', 'origin', `${temp.dir}/remotes/../../${host.split('/').slice(-2).join('/')}`),
    'another address to push to': (d) => gitIn(temp.dir, d, 'remote', 'set-url', '--push', 'origin', host),
    'a rule that rewrites addresses': (d) => gitIn(temp.dir, d, 'config', `url.${host}.pushInsteadOf`, temp.dir),
    'settings from another file': (d) => gitIn(temp.dir, d, 'config', 'include.path', join(home, '.gitconfig')),
    'another remote to push to': (d) => gitIn(temp.dir, d, 'config', 'branch.main.pushRemote', host),
    'a folder with hooks': (d) => gitIn(temp.dir, d, 'config', 'core.hooksPath', join(real.dir, 'hooks')),
    'a hook': (d) => { mkdirSync(join(d, '.git/hooks'), { recursive: true }); writeFileSync(join(d, '.git/hooks/pre-push'), mark('pre-push')); },
    'a .git file': (d) => { rmSync(join(d, '.git'), { recursive: true }); writeFileSync(join(d, '.git'), `gitdir: ${join(site, '.git')}\n`); },
    'a .git link': (d) => { rmSync(join(d, '.git'), { recursive: true }); symlinkSync(join(site, '.git'), join(d, '.git')); },
    'a repository inside': (d) => cpSync(host, join(d, 'themes/one/.git'), { recursive: true }),
    'a command to deploy': (d) => writeSettings(d, '"publish":\n  deploy: make deploy\n'),
    'a command to check': (d) => writeSettings(d, '{publish: {check: make}}\n'),
    'a command to run before': (d) => writeSettings(d, 'publish: {before: {run: make}}\n'),
    'asking other sites every day': (d) => writeSettings(d, 'external_links: daily\n'),
    'a staging repository elsewhere': (d) => writeSettings(d, `staging: {repository: ${host}}\n`),
    'a staging repository on the web': (d) => writeSettings(d, 'staging: {url: https://a.test/, repository: https://example.com/a.git}\n'),
    'a staging repository by SSH': (d) => writeSettings(d, 'staging: {repository: "git@example.com:a/b.git"}\n'),
    'a staging repository with a way back up': (d) => writeSettings(d, `staging: {repository: ${temp.dir}/remotes/../../${host.split('/').slice(-2).join('/')}}\n`),
    'a staging URL that could be real': (d) => writeSettings(d, 'staging: {url: https://staging.example.com/}\n'),
    'a staging setting that is not known here': (d) => writeSettings(d, 'staging: {deploy: make}\n'),
    'a link to elsewhere': (d) => symlinkSync(join(real.dir, 'outside'), join(d, 'content/again')),
  };
  let i = 0;
  for (const [what, spoil] of Object.entries(ways)) {
    const { dir } = copySite(temp.dir, site, `spoiled-${++i}`);
    spoil(dir);
    const refused = (run) => { try { run(); return ''; } catch (e) { return /is not safe/.test(e.message) ? e.message : ''; } };
    const why = refused(() => assertSafe(temp.dir, dir));
    check(`refused: ${what}`, why !== '' && refused(() => j.run('site', 'add', dir, '--name', `spoiled-${i}`)) !== '', why.replace(/.*Javert on: /, '').replaceAll(real.dir, '…').replaceAll(temp.dir, '…'));
  }
  let outside = '';
  try { j.run('site', 'add', site, '--name', 'real'); } catch (e) { outside = e.message; }
  check('refused: the real site itself', outside.includes('it is not in the temporary folder'));
  check('Javert was given none of those', j.run('site', 'list').trim().split('\n').filter((l) => /spoiled|real\b/.test(l)).length === 0);

  // `just try` takes the same way, and must not start with a copy that is refused.
  const tried = spawnSync('node', ['web/e2e/try.mjs', site], { cwd: REPO, encoding: 'utf8', timeout: 60000, env: { ...process.env, JAVERT_TEST_SPOIL: host } });
  check('just try refuses to start with a copy that has a remote elsewhere', tried.status !== 0 && /is not safe/.test(tried.stderr) && !/pairing code/.test(tried.stdout), tried.stderr.split('\n')[0].replaceAll(real.dir, '…'));
  // A repository that is made for a site which has none.
  const plain = makeSite(join(temp.dir, 'sites/plain'), { 'hugo.yaml': 'title: Plain\n' });
  assertSafe(temp.dir, plain);
  makeRepository(temp.dir, plain);
  commit(temp.dir, plain, 'Again');
  assertSafe(temp.dir, plain);
  const staging = giveStaging(temp.dir, plain);
  check('a copy gets a staging repository of its own, in the temporary folder', staging.startsWith(`${temp.dir}/`) && readFileSync(join(plain, '.javert/config.yaml'), 'utf8').includes(staging));
  check('the real site is still as before', state() === before && !existsSync(join(marks, 'pre-push')));
} catch (e) {
  check('the test ran to its end', false, e.stack);
  if (j) console.log(j.log().split('\n').slice(-6).join('\n'));
}
await j?.stop();
temp.remove();
real.remove();
process.exit(failed() ? 1 : 0);
