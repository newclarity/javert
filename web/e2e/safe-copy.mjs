// Copies Hugo sites for the tests and for `just try`, so that nothing that is
// done to a copy can reach the real site, or anything else outside the
// temporary folder. Javert's Publish button commits and pushes for real, so a
// copy has a Git repository of its own, whose only remote is a repository in
// the same temporary folder.
//
// Three things guard this, and each would be enough by itself:
// - safeEnv: Git can use only folders as remotes, sees none of the user's
//   settings, and has no keys to sign in with;
// - copySite: nothing of the site's own repository is copied;
// - assertSafe: looks at what is there, and refuses. Javert is given no site
//   in the tests before that.
import { execFileSync } from 'node:child_process';
import { cpSync, existsSync, lstatSync, mkdirSync, readdirSync, readFileSync, realpathSync, writeFileSync } from 'node:fs';
import { basename, dirname, join, relative, sep } from 'node:path';
import { parseDocument } from 'yaml';

/** Left out of a copy, wherever they are. */
const NEVER = new Set(['.git', 'node_modules']);
/** Left out at the top: what can be made again. A folder below can have the same name. */
const MADE_AGAIN = new Set(['public', 'resources', join('.javert', 'work')]);
const SETTINGS = '.javert/config.yaml';
/** When everything in a copy counts as published. Such pages cannot be deleted in the GUI. */
const PUBLISHED = '2020-01-01T00:00:00Z';

export const isInside = (path, folder) => {
  const rest = relative(folder, path);
  return rest === '' || (rest !== '..' && !rest.startsWith(`..${sep}`) && !rest.startsWith(sep));
};

/** The environment for all that is started here, and so for Javert's Git too. */
export function safeEnv(temp) {
  // Variables such as GIT_DIR and GIT_CONFIG_COUNT would lead Git elsewhere.
  const env = Object.fromEntries(Object.entries(process.env).filter(([name]) => !/^(GIT_|SSH_|GH_|GITHUB_)/.test(name)));
  return {
    ...env,
    GIT_ALLOW_PROTOCOL: 'file',
    GIT_CONFIG_GLOBAL: '/dev/null',
    GIT_CONFIG_SYSTEM: '/dev/null',
    GIT_CONFIG_NOSYSTEM: '1',
    GIT_CEILING_DIRECTORIES: dirname(temp),
    GIT_TERMINAL_PROMPT: '0',
    GIT_SSH_COMMAND: 'false',
    // A copy has the address of the real site, and Javert would look there
    // whether the changes are live. Hugo can use the network all the same, as
    // some sites need it to be built.
    JAVERT_LIVE_CHECK: 'off',
  };
}

const git = (temp, dir, args, more = {}) =>
  execFileSync('git', args, { cwd: dir, env: { ...safeEnv(temp), ...more }, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });

/**
 * Makes a repository of a folder, and one to push it to, in the temporary
 * folder. Returns the folder of the latter.
 */
export function makeRepository(temp, dir, { when = PUBLISHED } = {}) {
  const remote = join(temp, 'remotes', `${basename(dir)}.git`);
  mkdirSync(remote, { recursive: true });
  // A template can bring hooks.
  git(temp, remote, ['init', '-q', '--bare', '--template=', '--initial-branch=main']);
  git(temp, dir, ['init', '-q', '--template=', '--initial-branch=main']);
  git(temp, dir, ['config', 'user.name', 'Trial']);
  git(temp, dir, ['config', 'user.email', 'trial@example.com']);
  commit(temp, dir, 'The site as it was copied', when);
  git(temp, dir, ['remote', 'add', 'origin', remote]);
  git(temp, dir, ['push', '-q', '--set-upstream', 'origin', 'main']);
  git(temp, dir, ['remote', 'set-head', 'origin', 'main']);
  return remote;
}

/** Commits all that is in a copy. */
export function commit(temp, dir, message, when = new Date().toISOString()) {
  git(temp, dir, ['add', '-A', '--force']);
  git(temp, dir, ['commit', '-q', '--allow-empty', '--no-verify', '-m', message], { GIT_AUTHOR_DATE: when, GIT_COMMITTER_DATE: when });
}

/**
 * Gives a copy a staging site whose repository is in the temporary folder, so
 * that publishing to staging can be tried. Returns the folder of the repository.
 */
export function giveStaging(temp, dir) {
  const name = `${basename(dir)}-staging`;
  const remote = join(temp, 'remotes', `${name}.git`);
  mkdirSync(remote, { recursive: true });
  git(temp, remote, ['init', '-q', '--bare', '--template=', '--initial-branch=main']);
  const file = join(dir, SETTINGS);
  const settings = parseDocument(existsSync(file) ? readFileSync(file, 'utf8') : '');
  // No such host exists: .test is kept free for this.
  settings.set('staging', { url: `https://${name.toLowerCase().replaceAll(/[^a-z0-9-]+/g, '-')}.test/`, repository: remote });
  writeSettings(dir, settings.toString());
  commit(temp, dir, 'A staging site to try');
  git(temp, dir, ['push', '-q', 'origin', 'main']);
  assertSafe(temp, dir);
  return remote;
}

/** Runs Git in a copy, as the tests need it. */
export const gitIn = (temp, dir, ...args) => git(temp, dir, args).trim();

/** Gives a site these settings for Javert. */
export function writeSettings(dir, text) {
  const file = join(dir, SETTINGS);
  mkdirSync(dirname(file), { recursive: true });
  writeFileSync(file, text);
}

/** Takes out of a site's settings what Javert would do by itself, or with the site's own commands. */
function dropCommands(dir) {
  const file = join(dir, SETTINGS);
  if (!existsSync(file)) return;
  const settings = parseDocument(readFileSync(file, 'utf8'));
  if (settings.errors.length > 0) throw new Error(`${SETTINGS} cannot be read, so its commands cannot be taken out: ${settings.errors[0].message}`);
  if (settings.contents === null) return;
  // The branch goes too: the copy has only main.
  settings.delete('publish');
  // A staging site is as real as the live one. giveStaging makes one for the copy.
  settings.delete('staging');
  // Other sites are asked only if someone asks for it.
  settings.delete('external_links');
  writeFileSync(file, settings.toString());
}

/** Copies a site into the temporary folder, cut off from where it came from. */
export function copySite(temp, from, name = basename(from), { repository = true } = {}) {
  const dir = join(temp, 'sites', name);
  cpSync(from, dir, {
    recursive: true,
    // A link would lead back to the real site: what it leads to is copied.
    dereference: true,
    filter: (path) => !NEVER.has(basename(path).toLowerCase()) && !MADE_AGAIN.has(relative(from, path)) && existsSync(path),
  });
  dropCommands(dir);
  if (repository) makeRepository(temp, dir);
  assertSafe(temp, dir);
  return { name, dir };
}

/** Lists all that is in a folder, without following links. */
function* walk(dir) {
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const path = join(dir, entry.name);
    yield { path, name: entry.name, entry };
    if (entry.isDirectory()) yield* walk(path);
  }
}

/** Throws unless a site can only change what is in the temporary folder. */
export function assertSafe(temp, dir) {
  const refuse = (why) => {
    throw new Error(`${dir} is not safe to try Javert on: ${why}`);
  };
  const root = realpathSync(temp);
  if (!existsSync(dir)) refuse('it is not there');
  if (lstatSync(dir).isSymbolicLink() || !isInside(realpathSync(dir), root)) refuse('it is not in the temporary folder');
  for (const { path, name, entry } of walk(dir)) {
    if (entry.isSymbolicLink() && !(existsSync(path) && isInside(realpathSync(path), root))) refuse(`${path} is a link that leads out of the temporary folder`);
    if (name.toLowerCase() === '.git' && path !== join(dir, '.git')) refuse(`${path} is another repository`);
  }

  const settings = join(dir, SETTINGS);
  if (existsSync(settings)) {
    const { publish, external_links: links, staging } = parseDocument(readFileSync(settings, 'utf8')).toJS() ?? {};
    // All but the branch are commands, and so may be what a later version adds.
    if (Object.keys(Object(publish)).some((name) => name !== 'branch')) refuse('its settings have commands of their own to publish it');
    if (links) refuse('its settings have other sites asked by themselves');
    if (staging !== undefined && staging !== null) {
      const { repository, url, branch, ...others } = Object(staging);
      // Whatever a later version adds could lead elsewhere too.
      if (Object.keys(others).length > 0) refuse(`its settings have ${Object.keys(others).join(', ')} for staging`);
      if (repository !== undefined && !(typeof repository === 'string' && repository.startsWith(sep) && existsSync(repository) && isInside(realpathSync(repository), root))) refuse(`its staging repository is ${repository}`);
      if (url !== undefined && !/^https:\/\/[a-z0-9-]+\.test\/$/.test(url)) refuse(`its staging site is at ${url}`);
    }
  }

  const own = join(dir, '.git');
  if (!existsSync(own)) {
    // Git also looks in the folders above.
    let above = '';
    try {
      above = git(temp, dir, ['rev-parse', '--absolute-git-dir']).trim();
    } catch {
      return;
    }
    refuse(`it belongs to the repository ${above}`);
  }
  if (!lstatSync(own).isDirectory()) refuse('its .git leads to another repository');
  const used = realpathSync(git(temp, dir, ['rev-parse', '--path-format=absolute', '--git-common-dir']).trim());
  if (used !== realpathSync(own)) refuse(`its commits would go to ${used}`);
  if (existsSync(join(own, 'objects/info/alternates')) || existsSync(join(own, 'worktrees')) || existsSync(join(own, 'modules'))) refuse('its repository is tied to others');
  const hooks = join(own, 'hooks');
  if (existsSync(hooks) && readdirSync(hooks).length > 0) refuse('its repository has hooks');

  // Every setting, with the file that it is from.
  const parts = git(temp, dir, ['config', '--list', '--show-origin', '--null', '--includes']).split('\0').filter(Boolean);
  for (let i = 0; i < parts.length; i += 2) {
    const [name, value = ''] = parts[i + 1].split(/\n(.*)/s);
    if (parts[i] !== 'file:.git/config') refuse(`it has the setting ${name} from ${parts[i]}`);
    if (/^(url|include|includeif|submodule|credential|filter|alias)\.|^core\.(hookspath|sshcommand|worktree|fsmonitor|askpass|gitproxy)$|^remote\..*\.(pushurl|vcs|receivepack|uploadpack|proxy)$/.test(name)) {
      refuse(`it has the setting ${name}`);
    }
    if (/^remote\..*\.url$/.test(name) && !(value.startsWith(sep) && existsSync(value) && isInside(realpathSync(value), root))) refuse(`it has the remote ${value}`);
    if (/^remote\.pushdefault$|^branch\..*\.(remote|pushremote)$/.test(name) && value !== 'origin') refuse(`it pushes to ${value}`);
  }
}
