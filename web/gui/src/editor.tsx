// The editor of one post or page.
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import { ApiError, sitePath } from '@javert/shared/api';
import type { PageDetail, Site } from '@javert/shared/types';
import { movedOf, SiteWrites, takeDownOf, type Allowed, type PageChanges, type Redirect } from '@javert/shared/writes';
import { BodyEditor, type BodyHandle } from './body';
import { canEdit, changesIn, rebase, valuesOf, wholePage, wrongIn, type FormValues } from './changes';
import { Files } from './files';
import { carriedFor, dropCarried, leaving, offerUnsaved } from './handover';
import { useFeature, useLoad, useSettled } from './hooks';
import { KINDS, taxonomyLabel } from './labels';
import { allTerms } from './lists';
import { Moved, NoAddress, Redirected, TakenBy } from './moved';
import { OtherFields } from './other-fields';
import { NotYet, Problem } from './parts';
import { Preview } from './preview';
import { guardLeaving, linkTo } from './route';
import { api, noticeExpiry } from './session';
import { whyDown } from './words';

const MODES = { markdown: 'Markdown', preview: 'Preview', both: 'Side by side' };
type Mode = keyof typeof MODES;
const MODE_KEY = 'javert.mode';

const isMode = (text: string | null): text is Mode => text !== null && text in MODES;

const getPage = (site: string, id: number, signal?: AbortSignal) => api.get<PageDetail>(sitePath(site, `/pages/${id}`), {}, signal);

export function Editor({ site, id, reload }: { site: Site; id: number; reload: () => void }) {
  const page = useLoad((signal) => getPage(site.name, id, signal), [site.name, id]);
  const [carried] = useState(() => carriedFor(site.name, id));
  const [round, setRound] = useState(0);
  // Loading again must not replace what is being edited, so the form keeps the
  // first page that arrived.
  const first = useRef<PageDetail | null>(carried?.page ?? null);
  first.current ??= page.data;
  if (!first.current) {
    return (
      <main>
        <Problem error={page.error} again={page.again} />
      </main>
    );
  }
  const startOver = async () => {
    first.current = await getPage(site.name, id);
    dropCarried();
    setRound((n) => n + 1);
  };
  return <PageForm key={round} site={site} opened={first.current} typed={round === 0 ? (carried?.values ?? null) : null} reload={reload} startOver={startOver} />;
}

const allowedIn = (page: PageDetail) => JSON.stringify([takeDownOf(page, 'delete'), takeDownOf(page, 'make_draft')]);

/** What was sent to be saved. */
interface Attempt {
  /** The version that it is saved over. */
  version: string;
  changes: PageChanges;
  /** All that was in the form. */
  values: FormValues;
  /** Which edit it has. What was typed later is not in it. */
  at: number;
  redirect: boolean;
}

/** Whether two saves differ in the text at most, which has no say in a page's address. */
const sameSettings = (a: PageChanges | null, b: PageChanges) =>
  JSON.stringify({ ...a, body: undefined }) === JSON.stringify({ ...b, body: undefined });

interface PageFormProps {
  site: Site;
  /** The page as it was when the form opened. */
  opened: PageDetail;
  /** What was typed in an earlier form, if this one goes on from it. */
  typed: FormValues | null;
  reload: () => void;
  /** Drops what was typed, and opens the page as it is now. */
  startOver: () => Promise<void>;
}

function PageForm({ site, opened, typed, reload, startOver }: PageFormProps) {
  const [mode, setMode] = useState<Mode>(() => {
    const last = localStorage.getItem(MODE_KEY);
    return isMode(last) ? last : 'markdown';
  });
  /** The page as it was last read or saved: what the changes are changes to. */
  const [page, setPage] = useState(opened);
  const [start] = useState(() => ({ ...valuesOf(opened), ...typed }));
  const [terms, setTerms] = useState(start.terms);
  const [others, setOthers] = useState(start.others);
  const [wrong, setWrong] = useState('');
  const [edits, setEdits] = useState(typed ? 1 : 0);
  const [savedAt, setSavedAt] = useState(typed ? -1 : 0);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const [theirs, setTheirs] = useState<PageDetail | null>(null);
  const [gone, setGone] = useState(false);
  const [message, setMessage] = useState('');
  const [redirects, setRedirects] = useState<Redirect[]>([]);
  const attempt = useRef<Attempt | null>(null);
  /** Whether this form is saving or deleting the page, so that what is there is about to change. */
  const busy = useRef(false);
  const form = useRef<HTMLFormElement>(null);
  const body = useRef<BodyHandle>(null);
  const canSave = useFeature('PATCH /sites/{site}/pages/{id}');
  const canPreview = useFeature('PUT /sites/{site}/pages/{id}/draft');
  const writes = useMemo(() => new SiteWrites(api, site.name), [site.name]);
  const touch = useCallback(() => setEdits((n) => n + 1), []);

  // The inputs hold their own values. Only what needs them reads them.
  const latest = useRef({ page, terms, others, edits });
  latest.current = { page, terms, others, edits };
  const values = useCallback((): FormValues => {
    const { elements } = form.current!;
    const input = (name: string) => elements.namedItem(name) as HTMLInputElement;
    return {
      title: input('title').value,
      date: input('date').value,
      description: input('description').value,
      type: input('type').value,
      slug: input('slug').value,
      weight: input('weight').value,
      expiryDate: input('expiryDate').value,
      images: input('images').value,
      draft: input('draft').checked,
      archived: input('archived').checked,
      terms: latest.current.terms,
      others: latest.current.others,
      body: body.current!.text(),
    };
  }, []);
  const changes = useCallback(() => changesIn(latest.current.page, values()), [values]);

  // Whether anything differs is looked up only when typing stops, as it takes
  // longer the longer the text is. Until then an edit counts as a change.
  const settled = useSettled(edits, 400);
  const [same, setSame] = useState(false);
  useEffect(() => setSame(edits === settled && edits !== savedAt && changes() === null), [settled, savedAt, page]);
  const dirty = edits !== savedAt && !(same && edits === settled);

  // At once, so that it is never at odds with what the page says is saved.
  useLayoutEffect(() => {
    if (!dirty) return;
    const allow = guardLeaving(() => confirm('What you typed is not saved. Leave this page anyway?'));
    const withdraw = offerUnsaved(() => ({ site: site.name, page: latest.current.page, values: values() }));
    const warn = (e: BeforeUnloadEvent) => {
      if (!leaving()) e.preventDefault();
    };
    addEventListener('beforeunload', warn);
    return () => {
      allow();
      withdraw();
      removeEventListener('beforeunload', warn);
    };
  }, [dirty]);
  // The text that came along is in this form now, and it warns before it goes.
  useEffect(() => () => dropCarried(), []);

  const fail = (e: unknown) => {
    noticeExpiry(e);
    setError(e);
  };
  /** Saves what differs from base, which is the page that it is saved over. */
  const save = async (base = page) => {
    const now = changes();
    if (saving || !canSave || gone) return;
    const bad = wrongIn(page, values());
    setWrong(bad);
    if (bad) return;
    if (now === null) return setSavedAt(edits);
    await send({ version: base.version, changes: now, values: values(), at: edits, redirect: false });
  };
  /**
   * Sends what was refused once more. If a setting was changed since, the
   * refusal was about something else, so that is a new save.
   */
  const sendAgain = async (redirect: boolean) => {
    const last = attempt.current!;
    if (saving) return;
    if (sameSettings(changes(), last.changes)) await send({ ...last, redirect });
    else await save();
  };
  /**
   * Shows what the page has now wherever the form still has what was sent. It
   * can differ, as after saving over what someone else changed.
   */
  const adopt = (saved: PageDetail, sent: FormValues) => {
    const now = values();
    const page = valuesOf(saved);
    const { elements } = form.current!;
    for (const name of ['title', 'date', 'description', 'type', 'slug', 'weight', 'expiryDate', 'images'] as const) {
      if (now[name] === sent[name] && now[name] !== page[name]) (elements.namedItem(name) as HTMLInputElement).value = page[name];
    }
    for (const name of ['draft', 'archived'] as const) if (now[name] === sent[name]) (elements.namedItem(name) as HTMLInputElement).checked = page[name];
    if (now.body === sent.body && now.body !== page.body) body.current!.replace(page.body);
    if (now.terms === sent.terms) setTerms(page.terms);
    setOthers(rebase(now.others, sent.others, saved));
  };
  const send = async (now: Attempt) => {
    attempt.current = now;
    busy.current = true;
    setSaving(true);
    setError(null);
    setMessage('');
    setRedirects([]);
    try {
      const saved = await writes.savePage(page.id, now.version, now.changes, now.redirect);
      adopt(saved, now.values);
      setPage(saved);
      setTheirs(null);
      setRedirects(saved.redirects ?? []);
      // What was typed meanwhile is not saved yet.
      setSavedAt(now.at);
      dropCarried();
      setMessage('Saved');
      reload();
    } catch (e) {
      if (e instanceof ApiError && e.status === 412) {
        await getPage(site.name, page.id).then(setTheirs, fail);
      }
      fail(e);
    }
    busy.current = false;
    setSaving(false);
  };

  // The site changed, so this page may have too. What is typed stays. Only
  // another version counts, and that is not what a save of this form made.
  const opening = useRef(typed === null);
  useEffect(() => {
    if (opening.current) {
      opening.current = false;
      return;
    }
    if (saving) return;
    const stop = new AbortController();
    const isOver = () => stop.signal.aborted || busy.current;
    getPage(site.name, page.id, stop.signal).then(
      (now) => {
        if (isOver()) return;
        setGone(false);
        const known = latest.current.page;
        if (now.version === known.version) {
          // Whether it can be taken down depends on its address too.
          if (allowedIn(now) !== allowedIn(known)) setPage(now);
          setTheirs(null);
          setError((e: unknown) => (e instanceof ApiError && e.code === 'page_changed' ? null : e));
          return;
        }
        const typed = values();
        if (changesIn(known, typed) !== null || wrongIn(known, typed)) {
          setTheirs(now);
          return;
        }
        adopt(now, typed);
        setPage(now);
        setTheirs(null);
        // The preview is of what the page was. Nothing of this is unsaved.
        const next = latest.current.edits + 1;
        setEdits(next);
        setSavedAt(next);
        setMessage('Updated: the page was changed elsewhere');
      },
      (e) => {
        if (isOver()) return;
        noticeExpiry(e);
        // Anything else that is wrong shows when the user does something.
        if (e instanceof ApiError && e.status === 404) setGone(true);
      },
    );
    return () => stop.abort();
  }, [site.revision, site.version, saving]);

  /** Makes the page again where it was, after its file was deleted elsewhere. */
  const makeAgain = async () => {
    const bad = wrongIn(page, values());
    setWrong(bad);
    if (bad || saving) return;
    busy.current = true;
    setSaving(true);
    setError(null);
    try {
      const made = await writes.createPage(wholePage(page, values()));
      setGone(false);
      setPage(made);
      setSavedAt(latest.current.edits);
      dropCarried();
      reload();
      // Let the guard notice that there is nothing left to lose.
      if (made.id !== page.id) setTimeout(() => location.replace(linkTo(['sites', site.name, 'pages', made.id])));
      else setMessage('Saved');
    } catch (e) {
      fail(e);
    }
    busy.current = false;
    setSaving(false);
  };

  const latestSave = useRef(save);
  latestSave.current = save;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 's') {
        e.preventDefault();
        // A topic or tag that is typed but not added yet is added when its
        // field is left.
        const at = document.activeElement;
        if (at instanceof HTMLInputElement && at.closest('.terms')) {
          at.blur();
          setTimeout(() => latestSave.current());
        } else void save();
      }
    };
    addEventListener('keydown', onKey);
    return () => removeEventListener('keydown', onKey);
  });

  const remove = async () => {
    if (!confirm('Delete this page and the files in its folder? You can undo it under History.')) return;
    busy.current = true;
    try {
      await writes.deletePage(page.id, page.version);
      setSavedAt(edits);
      reload();
      // Let the guard notice that there is nothing left to lose.
      setTimeout(() => (location.hash = linkTo(['sites', site.name, 'pages'])));
    } catch (e) {
      busy.current = false;
      fail(e);
    }
  };

  const choose = (chosen: Mode) => {
    setMode(chosen);
    localStorage.setItem(MODE_KEY, chosen);
  };
  const code = error instanceof ApiError ? error.code : '';
  const moved = movedOf(error);
  const down = attempt.current && whyDown(error, attempt.current.changes);
  // Any other refusal says more than that the page was changed.
  const conflict = !gone && theirs !== null && (error === null || code === 'page_changed');
  const names = Object.keys(page.terms);
  const deleting = takeDownOf(page, 'delete');
  const drafting = takeDownOf(page, 'make_draft');
  const useImage = (name: string) => {
    const images = form.current!.elements.namedItem('images') as HTMLTextAreaElement;
    images.value = [...images.value.split('\n').filter((l) => l.trim() && l.trim() !== name), name].join('\n');
    touch();
  };
  return (
    <form
      ref={form}
      class="editor"
      onInput={touch}
      onSubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <div class="editor-bar">
        <a href={linkTo(['sites', site.name, 'pages'])}>← Posts</a>
        <fieldset class="modes">
          <legend class="hidden">How to show the text</legend>
          {Object.entries(MODES).map(([value, label]) => (
            // Not part of the page, so choosing one is no edit.
            <label key={value} onInput={(e) => e.stopPropagation()}>
              <input type="radio" name="mode" checked={mode === value} onChange={() => choose(value as Mode)} />
              <span>{label}</span>
            </label>
          ))}
        </fieldset>
        <span class="quiet" aria-live="polite">
          {saving ? <Saving /> : dirty ? 'Not saved' : message}
        </span>
        <button class="main" disabled={!canSave || !dirty || saving || gone} title="Ctrl+S, or ⌘S">
          Save
        </button>
      </div>
      <div class="notes">
        {canSave === false && <NotYet what="Saving" />}
        {wrong && <div class="problem" role="alert"><strong>{wrong}</strong><span>Nothing was saved yet.</span></div>}
        {gone && (
          <div class="problem" role="alert">
            <strong>This page was deleted elsewhere.</strong>
            <span>Your text is still here.</span>
            <button type="button" disabled={saving} onClick={makeAgain}>Save it as a new page</button>
          </div>
        )}
        {moved && (
          <Moved pages={moved} title="This would change an address that is online, so nothing was saved yet." action="Save and redirect the old URL"
            busy={saving} redirect={() => sendAgain(true)} cancel={() => setError(null)}>
            Your text is still here.
          </Moved>
        )}
        {code === 'urls_unknown' && <NoAddress error={error} busy={saving} again={() => sendAgain(attempt.current!.redirect)} />}
        {down && (
          <div class="problem" role="alert">
            <strong>This would take the page offline, so it was not saved.</strong>
            <span>{down} Your text is still here.</span>
          </div>
        )}
        {!moved && !conflict && !down && code !== 'urls_unknown' && <Problem error={error}>{code === 'url_taken' && <TakenBy site={site.name} error={error as ApiError} />}</Problem>}
        <Redirected redirects={redirects} />
        {conflict && (
          <div class="problem" role="alert">
            <strong>This page was changed since you opened it.</strong>
            <span>Your text is still here, and is not saved.</span>
            <button type="button" disabled={saving} onClick={() => save(theirs)}>
              Save mine over it
            </button>
            <button type="button" disabled={saving} onClick={() => confirm('Drop what you typed, and open the page as it is now?') && void startOver().catch(fail)}>
              Drop mine
            </button>
            <details>
              <summary>Show the text as it is now</summary>
              <pre class="theirs">{theirs.body}</pre>
            </details>
          </div>
        )}
      </div>
      <div class="editor-main">
        <label class="title">
          <span class="hidden">Title</span>
          <input name="title" placeholder="Title" defaultValue={start.title} disabled={!canEdit(page, 'title')} />
        </label>
        <div class={`panes ${mode}`}>
          {/* Hidden rather than taken away, so that it keeps its text and place. */}
          <div class="pane" hidden={mode === 'preview'}>
            <BodyEditor ref={body} initial={start.body} />
          </div>
          {mode !== 'markdown' && (
            <div class="pane">
              {canPreview === false && <NotYet what="The preview" />}
              {canPreview && <Preview writes={writes} id={page.id} edits={edits} changes={() => changes() ?? {}} />}
            </div>
          )}
        </div>
      </div>
      <aside>
        <p>
          <span class="quiet path">{page.path}</span>
          {page.kind !== 'page' && <span class="quiet"> ({KINDS[page.kind] ?? page.kind})</span>}
        </p>
        <label>
          <span>Date</span>
          <input name="date" defaultValue={start.date} placeholder="2026-01-31" disabled={!canEdit(page, 'date')} />
        </label>
        <label>
          <span>Description</span>
          <textarea name="description" rows={3} defaultValue={start.description} disabled={!canEdit(page, 'description')} />
        </label>
        <label>
          <span>Slug</span>
          <input name="slug" defaultValue={start.slug} disabled={!canEdit(page, 'slug')} aria-describedby="about-slug" />
          <small id="about-slug">The page’s name in its address. Without one, Hugo uses the file’s name or the title.</small>
        </label>
        <label>
          <span>Weight</span>
          <input name="weight" inputMode="numeric" defaultValue={start.weight} disabled={!canEdit(page, 'weight')} aria-describedby="about-weight" />
          <small id="about-weight">Its place in lists: 1 comes first, and pages without a weight last.</small>
        </label>
        <label>
          <span>Expiry date</span>
          <input name="expiryDate" defaultValue={start.expiryDate} placeholder="2026-01-31" disabled={!canEdit(page, 'expiryDate')} aria-describedby="about-expiry" />
          <small id="about-expiry">From that day on, publishing the site leaves this page out.</small>
        </label>
        {names.map((name) => (
          <TermsField key={name} site={site} language={page.language} taxonomy={name} label={taxonomyLabel(name, names)} chosen={terms[name] ?? []}
            choose={(list) => {
              setTerms({ ...terms, [name]: list });
              touch();
            }} />
        ))}
        <label>
          <span>Type</span>
          <input name="type" defaultValue={start.type} placeholder={start.type ? '' : page.type} disabled={!canEdit(page, 'type')} />
        </label>
        <label>
          <span>Images, one on each line</span>
          <textarea name="images" rows={2} defaultValue={start.images} disabled={!canEdit(page, 'images')} />
        </label>
        {!canEdit(page, 'images') && <p class="quiet">These images have settings of their own, so they can only be edited in the file.</p>}
        <label class="check">
          <input type="checkbox" name="draft" defaultChecked={start.draft} disabled={!page.draft && !drafting.allowed} />
          <span>Draft</span>
        </label>
        {!page.draft && drafting.why && drafting.why !== deleting.why && <p class="quiet">{drafting.why}</p>}
        <label class="check">
          <input type="checkbox" name="archived" defaultChecked={start.archived} />
          <span>Archived</span>
        </label>
        <Files site={site.name} path={page.path} writes={writes} id={page.id} insert={(markdown) => body.current!.insert(markdown)} useImage={useImage} changed={reload} />
        <OtherFields
          page={page}
          fields={others}
          set={(fields) => {
            setOthers(fields);
            touch();
          }}
        />
        <DeletePart {...deleting} remove={remove} />
      </aside>
    </form>
  );
}

/** Says that a page is being saved, and after a while that it still is. */
function Saving() {
  const [slow, setSlow] = useState(false);
  useEffect(() => {
    const timer = setTimeout(() => setSlow(true), 1500);
    return () => clearTimeout(timer);
  }, []);
  return slow ? <span title="Hugo may be working out the address. You can go on typing.">Still saving… <progress aria-label="Saving" /></span> : <>Saving…</>;
}

function DeletePart({ allowed, why, until, remove }: Allowed & { remove: () => void }) {
  const there = useFeature('DELETE /sites/{site}/pages/{id}');
  if (there === null) return null;
  if (!there) return <NotYet what="Deleting pages" />;
  return (
    <div>
      <button type="button" class="danger" disabled={!allowed} onClick={remove}>
        Delete…
      </button>
      {why && <p class="quiet">{why}</p>}
      {allowed && until && <p class="quiet">It is live, and can still be deleted until {new Date(until).toLocaleString()}.</p>}
    </div>
  );
}

interface TermsFieldProps {
  site: Site;
  language: string;
  taxonomy: string;
  label: string;
  chosen: string[];
  choose: (terms: string[]) => void;
}

/** A page's terms in one taxonomy, which can be taken out and added. */
export function TermsField({ site, language, taxonomy, label, chosen, choose }: TermsFieldProps) {
  const [typed, setTyped] = useState('');
  const known = useLoad((signal) => allTerms(site.name, signal), [site.name, site.revision]);
  const names = (known.data ?? [])
    .filter((t) => t.language === language && t.taxonomy.toLowerCase() === taxonomy.toLowerCase())
    .map((t) => t.name);
  const add = () => {
    const name = typed.trim();
    if (name && !chosen.some((c) => c.toLowerCase() === name.toLowerCase())) choose([...chosen, name]);
    setTyped('');
  };
  const listId = `terms-${taxonomy}`;
  return (
    <fieldset class="terms">
      <legend>{label}</legend>
      {chosen.map((name) => (
        <span class="chip" key={name}>
          {name}
          <button type="button" aria-label={`Take out ${name}`} onClick={() => choose(chosen.filter((c) => c !== name))}>
            ×
          </button>
        </span>
      ))}
      <input
        aria-label={`Add to ${label}`}
        placeholder="Add…"
        list={listId}
        value={typed}
        onInput={(e) => setTyped(e.currentTarget.value)}
        onKeyDown={(e) => {
          if (e.key !== 'Enter' && e.key !== ',') return;
          e.preventDefault();
          add();
        }}
        onBlur={add}
      />
      <datalist id={listId}>
        {names.map((name) => (
          <option key={name} value={name} />
        ))}
      </datalist>
    </fieldset>
  );
}
