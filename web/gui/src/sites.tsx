// The first page: all sites, as a list or as cards, with pictures of their home
// pages. The pictures come when they are there; nothing waits for them. The user
// puts the sites in order, and aside in the archive. The service keeps all that.
import { useEffect, useLayoutEffect, useRef, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { Display, List, SiteSummary } from '@javert/shared/types';
import { useDrag, type Drag } from './drag';
import { useLoad } from './hooks';
import { count } from './labels';
import { beside, moved, sameOrder, step, undoOf, type Move } from './order';
import { Problem } from './parts';
import { linkTo } from './route';
import { api, noticeExpiry } from './session';
import { useVersions } from './watch';

const VIEWS = { cards: 'Cards', list: 'List' };
type View = keyof typeof VIEWS;
const AGAIN_AFTER = 1500;

const STATES = { asleep: '', loading: 'Loading…', ready: '', failed: 'Could not be loaded' };
const ONLY_HERE = 'Archiving moves a site only here in Javert. Its files and the live site stay as they are.';

const titleOf = (s: SiteSummary) => s.title || s.name;

/** What was done last, to tell the user and to undo it. */
interface Done {
  text: string;
  name: string;
  undo: Move;
}

/** A site that the user moves with the keyboard, and the list from before that. */
interface Held {
  name: string;
  from: SiteSummary[];
}

/** changed is called after the sites were put in another order, or archived. */
export function Sites({ changed }: { changed: () => void }) {
  const sites = useLoad((signal) => api.get<List<SiteSummary>>('/sites', { thumbnails: true }, signal), []);
  const chosen = useLoad((signal) => api.get<Display>('/display', {}, signal), []);
  const [display, setDisplay] = useState<Display | null>(null);
  useEffect(() => {
    if (chosen.data) setDisplay(chosen.data);
  }, [chosen.data]);
  const [error, setError] = useState<unknown>(null);
  const fail = (e: unknown) => {
    noticeExpiry(e);
    setError(e);
  };
  const choose = (change: Partial<Display>) => {
    setDisplay((d) => d && { ...d, ...change });
    api.send('PATCH', '/display', { body: change }).catch(fail);
  };

  // The list as the user left it, until the service has it like that too.
  const [mine, setMine] = useState<SiteSummary[] | null>(null);
  const [held, setHeld] = useState<Held | null>(null);
  const [done, setDone] = useState<Done | null>(null);
  const [said, setSaid] = useState('');
  const sending = useRef(0);
  useEffect(() => {
    if (sending.current === 0 && !held) setMine(null);
  }, [sites.data]);
  const list = mine ?? sites.data?.items;

  const busy = sites.data?.items.some((s) => s.state === 'loading' || s.thumbnail?.state === 'making');
  useEffect(() => {
    if (!busy || sites.loading) return;
    const timer = setTimeout(sites.again, AGAIN_AFTER);
    return () => clearTimeout(timer);
  }, [busy, sites.loading]);
  const versions = useRef(new Map<string, string>());
  useVersions(sites.data?.items.filter((s) => !s.archived && s.state === 'ready').map((s) => s.name) ?? [], (name, version) => {
    // The first answer can be about a change since the list was loaded.
    if (versions.current.get(name) !== version) sites.again();
    versions.current.set(name, version);
  });
  // Another tab or the command line may have changed the list.
  useEffect(() => {
    addEventListener('focus', sites.again);
    return () => removeEventListener('focus', sites.again);
  }, []);

  /** Moves a site here at once, and then in the service. from is the list before it. */
  const move = async (name: string, change: Move, from = list!) => {
    const next = moved(from, name, change);
    setMine(next);
    setError(null);
    if (sameOrder(from, next)) return;
    const site = next.find((s) => s.name === name)!;
    const title = titleOf(site);
    const was = from.find((s) => s.name === name)!.archived;
    setDone(null);
    sending.current++;
    try {
      await api.send('PATCH', sitePath(name), { body: change });
      if (site.archived !== was) {
        setDone({ name, undo: undoOf(from, name), text: site.archived ? `${title} is archived. ${ONLY_HERE}` : `${title} is active again.` });
      } else {
        setSaid(`${title} is now ${position(next, name)}.`);
      }
      changed();
    } catch (e) {
      fail(e);
    }
    sending.current--;
    // That also brings back how it is if it could not be changed.
    sites.again();
  };

  const view: View = display?.sites_view ?? 'list';
  const { drag, start } = useDrag(list ?? [], view === 'cards', (name, change) => void move(name, change));

  const onGrip = (e: KeyboardEvent, name: string) => {
    const by = { ArrowUp: -1, ArrowLeft: -1, ArrowDown: 1, ArrowRight: 1 }[e.key] as 1 | -1 | undefined;
    const title = titleOf(list!.find((s) => s.name === name)!);
    if (e.key === ' ' || e.key === 'Enter') {
      e.preventDefault();
      if (!held) {
        setHeld({ name, from: list! });
        setMine(list!);
        setSaid(`${title} is picked up. It is ${position(list!, name)}. Move it with the arrow keys, drop it with Space, or cancel with Escape.`);
        return;
      }
      drop();
    } else if (held && by) {
      e.preventDefault();
      const change = step(list!, name, by);
      const next = change ? moved(list!, name, change) : list!;
      setMine(next);
      setSaid(`${title} is ${position(next, name)}.`);
    } else if (held && e.key === 'Escape') {
      setHeld(null);
      setMine(null);
      setSaid(`${title} is back where it was.`);
    }
  };
  /** Sends where a site went that was moved with the keyboard. */
  const drop = () => {
    if (!held) return;
    const section = list!.filter((s) => s.archived === list!.find((s) => s.name === held.name)!.archived);
    const at = section.findIndex((s) => s.name === held.name);
    const other = section[at + 1] ?? section[at - 1];
    setHeld(null);
    if (!other || sameOrder(held.from, list!)) {
      setMine(null);
      setSaid('It is where it was.');
      return;
    }
    void move(held.name, { before: beside(list!, held.name, other.name, !section[at + 1]).before }, held.from);
  };

  const sections: [key: 'active' | 'archived', title: string, open: boolean, sites: SiteSummary[]][] = [
    ['active', 'Active', display?.active_open ?? true, list?.filter((s) => !s.archived) ?? []],
    ['archived', 'Archived', display?.archived_open ?? false, list?.filter((s) => s.archived) ?? []],
  ];
  // What was chosen is known in a moment, and nothing should jump then.
  const shown = list && (display || chosen.error);
  return (
    <main>
      <div class="sites-bar">
        <h1>Your sites</h1>
        <div class="switch" role="group" aria-label="Show the sites as">
          {(Object.keys(VIEWS) as View[]).map((v) => (
            <button key={v} type="button" aria-pressed={view === v} onClick={() => choose({ sites_view: v })}>
              {VIEWS[v]}
            </button>
          ))}
        </div>
      </div>
      <Problem error={sites.error ?? chosen.error} again={() => { sites.again(); chosen.again(); }} />
      <Problem error={error} />
      <div role="status">
        {done && (
          <p class="done">
            <span>{done.text}</span>
            <button type="button" onClick={() => void move(done.name, done.undo)}>Undo</button>
            <button type="button" onClick={() => setDone(null)}>Close</button>
          </p>
        )}
      </div>
      <p class="hidden" aria-live="assertive">{said}</p>
      <p class="hidden" id="grip-help">Press Space to pick it up, and then move it with the arrow keys.</p>
      {list?.length === 0 && (
        <p>
          Javert has no sites yet. Add one in the terminal, with <code>javert site add</code> and the site’s folder.
        </p>
      )}
      {shown && list.length > 0 && sections.map(([key, title, open, some]) => (
        <section key={key} class={`sites-part${drag?.move && drag.into === key && !drag.mark ? ' drop-here' : ''}`} data-section={key} aria-label={`${title} sites`}>
          <h2>
            <button type="button" aria-expanded={open} onClick={() => choose({ [`${key}_open`]: !open })}>
              <span aria-hidden="true">{open ? '▾' : '▸'}</span> {title} <span class="quiet">{some.length.toLocaleString()}</span>
            </button>
          </h2>
          {open && key === 'archived' && <p class="quiet">{ONLY_HERE}</p>}
          {open && key === 'active' && some.length === 0 && <p class="quiet">All sites are archived.</p>}
          {open && (
            <ul class={`sites as-${view}`}>
              {some.map((s) => (
                <Row key={s.name} site={s} drag={drag} held={held?.name === s.name} start={start} onGrip={onGrip}
                  letGo={drop} archive={() => void move(s.name, { archived: !s.archived })} />
              ))}
            </ul>
          )}
        </section>
      ))}
    </main>
  );
}

/** Says where a site is in its section. */
function position(list: SiteSummary[], name: string): string {
  const section = list.filter((s) => s.archived === list.find((s) => s.name === name)?.archived);
  return `number ${section.findIndex((s) => s.name === name) + 1} of ${section.length}`;
}

interface RowProps {
  site: SiteSummary;
  drag: Drag | null;
  /** Whether the user moves it with the keyboard. */
  held: boolean;
  start: (e: PointerEvent, name: string) => void;
  onGrip: (e: KeyboardEvent, name: string) => void;
  /** The focus went elsewhere while it was held. */
  letGo: () => void;
  archive: () => void;
}

function Row({ site: s, drag, held, start, onGrip, letGo, archive }: RowProps) {
  const grip = useRef<HTMLButtonElement>(null);
  // Going to another place in the page takes the focus away.
  useLayoutEffect(() => {
    if (held && document.activeElement !== grip.current) grip.current?.focus();
  });
  const mine = drag?.name === s.name;
  const mark = !mine && drag?.move && drag.mark?.name === s.name ? (drag.mark.after ? ' drop-after' : ' drop-before') : '';
  return (
    <li data-site={s.name} class={`${mine ? 'dragged' : held ? 'held' : ''}${mark}`} style={mine ? { transform: `translate(${drag.x}px, ${drag.y}px)` } : undefined}
      onPointerDown={(e) => start(e, s.name)}>
      <Picture site={s} />
      <a class="site-name" draggable={false} href={linkTo(['sites', s.name, 'pages'])}>{titleOf(s)}</a>
      <div class="site-about">
        {s.title && s.title !== s.name && <div>{s.name}</div>}
        <div class="quiet">{STATES[s.state] || s.base_url}</div>
        {s.problems > 0 && <a class="site-problems" draggable={false} href={linkTo(['sites', s.name, 'about'])}>{count(s.problems, 'warning')}</a>}
      </div>
      <div class="site-counts quiet">
        {s.posts !== null && <span>{count(s.posts, 'post')}</span>}
        {s.pages !== null && <span>{count(s.pages, 'page')}</span>}
      </div>
      <div class="site-tools">
        <button type="button" class="archive" title={s.archived ? undefined : ONLY_HERE} aria-label={`${s.archived ? 'Make active' : 'Archive'}: ${titleOf(s)}`} onClick={archive}>
          {s.archived ? 'Make active' : 'Archive'}
        </button>
        <button ref={grip} type="button" class="grip" title="Drag to move" aria-label={`Move ${titleOf(s)}`} aria-describedby="grip-help" aria-pressed={held}
          onKeyDown={(e) => onGrip(e, s.name)}
          onBlur={() => held && setTimeout(() => document.activeElement !== grip.current && letGo())}>
          <span aria-hidden="true">⠿</span>
        </button>
      </div>
    </li>
  );
}

/** The last picture of each site, so that it is there at once when the user comes back. */
const pictures = new Map<string, { version: string; url: string }>();

function Picture({ site }: { site: SiteSummary }) {
  const version = site.thumbnail?.version ?? null;
  const [, setShown] = useState('');
  useEffect(() => {
    const known = pictures.get(site.name);
    if (!version || known?.version === version) return;
    const stop = new AbortController();
    api.bytes(sitePath(site.name, '/thumbnail'), stop.signal).then(
      (picture) => {
        if (known) URL.revokeObjectURL(known.url);
        pictures.set(site.name, { version, url: URL.createObjectURL(picture) });
        setShown(version);
      },
      // The placeholder stays.
      () => {},
    );
    return () => stop.abort();
  }, [site.name, version]);
  const picture = pictures.get(site.name);
  return (
    <div class="site-picture" aria-hidden="true">
      {picture ? <img src={picture.url} alt="" draggable={false} /> : <span>{(site.title || site.name).slice(0, 1).toUpperCase()}</span>}
    </div>
  );
}
