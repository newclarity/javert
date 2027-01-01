// Renames, merges, splits, removes and moves topics and tags, and changes many
// posts, in a real Chrome with the real service: on a site made for it and on
// copies of the test sites. Each is undone, and all files are compared.
//   node e2e/plans.mjs [folder for screenshots]
// It takes the small test sites, or with JAVERT_TEST_ALL=1 all of them, which
// takes some minutes, as Hugo is asked for the addresses again and again.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { mkdirSync, readdirSync, readFileSync } from 'node:fs';
import { join, relative } from 'node:path';
import { checks, chrome, copySites, javert, makeSite, tempFolder, until } from './lib.mjs';

const everySite = !!process.env.JAVERT_TEST_ALL;
const shots = process.argv[2];
if (shots) mkdirSync(shots, { recursive: true });
const temp = tempFolder();
const { check, failed } = checks();
const j = javert(temp.dir);
let browser;

/** All files of a site and what is in them, except what Javert and Hugo keep there. */
function filesOf(dir) {
  // Javert clears up in its folder meanwhile, so that is not even looked into.
  const own = new Set(['.javert', '.git', '.hugo_build.lock']);
  return new Map(
    readdirSync(dir, { withFileTypes: true })
      .filter((e) => !own.has(e.name))
      .flatMap((e) => (e.isDirectory() ? readdirSync(join(dir, e.name), { recursive: true, withFileTypes: true }) : [e]))
      .filter((e) => e.isFile())
      .map((e) => join(e.parentPath, e.name))
      .sort()
      .map((f) => [relative(dir, f), createHash('sha256').update(readFileSync(f)).digest('hex')]),
  );
}
const differing = (a, b) => [...new Set([...a.keys(), ...b.keys()])].filter((f) => a.get(f) !== b.get(f));

try {
  const made = makeSite(join(temp.dir, 'sites', 'made'), {
    'hugo.yaml': 'baseURL: https://made.test/\ntitle: Made\n',
    'layouts/all.html': '{{ .Title }}{{ .Content }}',
    'content/categories/even/_index.md': '---\ntitle: Even\n---\n',
    ...Object.fromEntries(Array.from({ length: 70 }, (_, i) => [`content/news/p${i}.md`,
      `---\ntitle: News ${i} # remark\ncategories: [${i % 2 ? 'Odd' : 'Even'}]\ntags: [All, ${i % 3 ? 'Some' : 'Few'}]\n---\nText, and [even ones](/categories/even/).\r\n`])),
  });
  const sites = [{ name: 'made', dir: made }, ...copySites(temp.dir, (name) => everySite || /example/.test(name))];
  for (const s of sites) j.run('site', 'add', s.dir, '--name', s.name);
  await j.start();
  const { token } = (await j.send('POST', '/pairings', { body: { code: j.code(), name: 'Test browser' } })).body;
  const api = async (path) => (await j.send('GET', path, { token })).body;
  browser = await chrome(temp.dir);
  console.log(await browser.version());

  const problems = [];
  const use = async ({ name, dir }) => {
    await until(`${name} to load`, async () => { const s = await api(`/sites/${name}`); return s.state === 'ready' && s.urls_error === ''; }, 60000);
    const { code } = (await j.send('POST', '/pairing-codes', { token })).body;
    const tab = await browser.open(`http://127.0.0.1:${j.port}/#${new URLSearchParams({ code, to: `/sites/${name}/pages` })}`);
    await tab.see('Search titles');
    const click = (text) => tab.until(`the button ${text}`, `(() => { const b = [...document.querySelectorAll('button')].find((b) => b.innerText.trim().startsWith(${JSON.stringify(text)}) && !b.disabled); b?.click(); return !!b; })()`);
    const fill = async (selector, text) => { await tab.until(selector, `(() => { const i = document.querySelector(${JSON.stringify(selector)}); i?.focus(); i?.select(); return !!i; })()`); await tab.type(text); };
    const go = async (hash, selector) => { await tab.run(`location.hash = '#/sites/${name}'`); await tab.run(`location.hash = ${JSON.stringify(`#/sites/${name}/${hash}`)}`); await tab.until(hash, `document.querySelector(${JSON.stringify(selector)})`); };
    const tick = (what) => tab.until(`a box for ${what}`, `(() => { const b = [...document.querySelectorAll('td.tick input')].find((b) => b.getAttribute('aria-label') === ${JSON.stringify(`Tick ${what}`)}); if (b && !b.checked) b.click(); return !!b; })()`);
    const shot = async (file) => { if (shots && name === 'made') await tab.screenshot(join(shots, `${file}.png`)); };
    const original = filesOf(dir);

    /** Carries out the plan that is asked for, compares, and undoes it. */
    const tryOut = async (what, ask, inspect = () => true) => {
      await ask();
      await click('Show what would change');
      await tab.until(`the plan to ${what}`, 'document.querySelector("h1")?.innerText && location.hash.includes("/plans/") || document.querySelector(".problem")');
      const refusal = await tab.run('document.querySelector(".problem")?.innerText');
      if (refusal) return check(`${name}: ${what}`, false, refusal);
      const untouched = differing(original, filesOf(dir)).length === 0;
      const id = await tab.run('location.hash.split("/").at(-1)');
      const plan = await api(`/sites/${name}/plans/${id}?limit=500`);
      await shot(`plan-${what.split(' ')[0]}`);
      if (plan.files.total > 100) {
        await click('Next');
        await tab.see(plan.files.items[100].path);
      }
      await click('Change ');
      await tab.see('Done.');
      const changed = differing(original, filesOf(dir));
      const announced = plan.files.items.map((f) => f.path).sort();
      const good = await inspect(plan);
      await go('history', '.list tbody tr');
      await click('Undo…');
      await tab.until('the plan to undo', 'location.hash.includes("/plans/") && document.querySelector("h1")');
      await click('Change ');
      await tab.see('Done.');
      const left = differing(original, filesOf(dir));
      check(`${name}: ${what}, and undo it`, untouched && good && changed.sort().join() === announced.join() && left.length === 0,
        `${plan.files.total} files, ${plan.redirects.length} redirects, ${plan.warnings.length} warnings${left.length ? `; not as before: ${left}` : ''}${good ? '' : '; not what was asked for'}`);
    };

    for (const taxonomy of [...new Set((await api(`/sites/${name}`)).taxonomies.map((t) => t.name))]) {
      const list = `terms?taxonomy=${encodeURIComponent(taxonomy)}&sort=-current_pages`;
      const terms = (await api(`/sites/${name}/terms?taxonomy=${encodeURIComponent(taxonomy)}&sort=-current_pages&limit=100`)).items.filter((t) => t.current_pages + t.archived_pages > 0);
      const [first, second] = terms.filter((t) => t.language === terms[0].language);
      if (!first) continue;
      const start = async (label, ...names) => { await go(list, '.tick input'); for (const n of names) await tick(n); await click(label); };
      await tryOut(`rename in ${taxonomy}`, async () => { await start('Rename…', first.name); await fill('.action-form form input', 'Renamed here'); },
        async () => (await api(`/sites/${name}/terms?q=Renamed`)).items.some((t) => t.current_pages === first.current_pages));
      if (!second) continue;
      await tryOut(`merge in ${taxonomy}`, () => start('Merge…', first.name, second.name));
      if (taxonomy !== terms[0].taxonomy) continue;
      await tryOut(`split in ${taxonomy}`, async () => { await start('Split…', second.name); await fill('.action-form form textarea', 'Part one\nPart two'); await tab.see('Which pages get which'); },
        async () => (await api(`/sites/${name}/terms?q=Part`)).total === 2);
      await tryOut(`remove in ${taxonomy}`, () => start('Remove…', second.name));
    }
    const names = [...new Set((await api(`/sites/${name}`)).taxonomies.filter((t) => t.terms > 0).map((t) => t.name))];
    if (names.length > 1) {
      const from = names.includes('categories') ? 'categories' : names[0];
      const to = names.find((n) => n !== from);
      const term = (await api(`/sites/${name}/terms?taxonomy=${from}&sort=-current_pages&limit=1`)).items[0];
      await tryOut(`move from ${from} to ${to}`, async () => {
        await go(`terms?taxonomy=${from}&sort=-current_pages`, '.tick input'); await tick(term.name); await click('Move out of'); await fill('.action-form form input', to);
      });
    }
    const [post] = (await api(`/sites/${name}/pages?kind=page&archived=false&limit=1`)).items;
    if (post) {
      const tags = names.at(-1);
      await tryOut('archive the posts that are ticked', async () => {
        await go('pages', '.tick input'); await tick(post.title || post.path); await click('Change several…');
        await tab.run(`(() => { const s = document.querySelector('.action-form select'); s.value = 'true'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
        if (tags && name === 'made') { await fill('.action-form .terms input', 'Bulk'); await tab.key('Enter'); }
      }, async () => (await api(`/sites/${name}/pages/${post.id}`)).archived);
      const { type } = post;
      await tryOut(`rename the type ${type}`, async () => {
        await go('types', '.list button');
        await tab.run(`[...document.querySelectorAll('.list tbody tr')].find((r) => r.cells[0].innerText === ${JSON.stringify(type)}).querySelector('button').click()`);
        await fill('main form input', 'story');
      }, async () => (await api(`/sites/${name}/types`)).items.some((t) => t.type === 'story'));
    }
    if (name === 'made') {
      await tryOut('archive all that the filters find', async () => {
        await go('pages?q=News', '.tick input'); await click('Change several…');
        await tab.run('document.querySelectorAll("[name=which]")[1].click()');
        await tab.run(`(() => { const s = document.querySelector('.action-form select'); s.value = 'true'; s.dispatchEvent(new Event('change', { bubbles: true })); })()`);
      }, async (plan) => plan.files.total === 70);
      await go('terms?taxonomy=tags', '.tick input'); await tick('All'); await click('Move out of'); await fill('.action-form form input', 'topics');
      await click('Show what would change');
      await tab.see('The site has no taxonomy called “topics” yet');
      check('made: moving to a taxonomy that the config lacks says what to add', true);
      await go('history', '.list tbody tr');
      const history = await tab.run('document.querySelector("main").innerText');
      check('made: the history says what was done, and by which browser', /Javert in \w+/.test(history) && history.includes('undone'));
      await shot('history');
      // The site changes between the plan and carrying it out.
      await go('terms?taxonomy=tags', '.tick input'); await tick('Few'); await click('Rename…'); await fill('.action-form form input', 'Late'); await click('Show what would change');
      await tab.see('Nothing is changed yet');
      execFileSync('sh', ['-c', `printf 'More.\\n' >> "${dir}/content/news/p1.md"`]);
      await click('Change ');
      await tab.see('The site changed since this list was made');
      check('made: a plan that is out of date is refused, with a reason', true);
    }
    problems.push(...tab.problems.filter((p) => !/the server responded with a status of (400|409)/i.test(p)));
    await tab.close();
  };
  // Each site has a tab of its own, so they do not wait for each other.
  const results = await Promise.allSettled(sites.map(use));
  results.forEach((r, i) => r.status === 'rejected' && check(`${sites[i].name}: the test ran to its end`, false, r.reason.stack));
  check('nothing went wrong in the pages', problems.length === 0, problems);
} catch (e) {
  check('the test ran to its end', false, e.stack);
}
if (failed()) {
  for (const t of (await browser?.targets().catch(() => [])) ?? []) {
    if (t.type !== 'page' || !t.url.startsWith('http://127')) continue;
    console.log(`     ${t.url} shows: ${JSON.stringify((await (await browser.attach(t.targetId)).run('document.querySelector("main")?.innerText').catch(String))?.slice(0, 700))}`);
  }
}
await browser?.close();
await j.stop();
temp.remove();
process.exit(failed() ? 1 : 0);
