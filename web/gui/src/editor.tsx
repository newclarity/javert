// The editor of one post or page.
import { useEffect, useRef, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { PageDetail, Site } from '@javert/shared/types';
import { BodyEditor } from './body';
import { useFeature, useLoad } from './hooks';
import { KINDS, taxonomyLabel } from './labels';
import { allTerms } from './lists';
import { NotYet, Problem } from './parts';
import { guardLeaving, linkTo } from './route';
import { api } from './session';

const MODES = { markdown: 'Markdown', preview: 'Preview', both: 'Side by side' };
type Mode = keyof typeof MODES;
const MODE_KEY = 'javert.mode';

const isMode = (text: string | null): text is Mode => text !== null && text in MODES;

/** Front matter keys that have a field of their own in the form. */
const OWN_FIELDS = ['title', 'date', 'description', 'type', 'images', 'draft'];

export function Editor({ site, id }: { site: Site; id: number }) {
  const page = useLoad((signal) => api.get<PageDetail>(sitePath(site.name, `/pages/${id}`), {}, signal), [site.name, id]);
  // Loading again must not replace what is being edited, so the form keeps the
  // first page that arrived.
  const first = useRef<PageDetail | null>(null);
  first.current ??= page.data;
  if (first.current) return <PageForm site={site} page={first.current} />;
  return (
    <main>
      <Problem error={page.error} again={page.again} />
    </main>
  );
}

function PageForm({ site, page }: { site: Site; page: PageDetail }) {
  const [mode, setMode] = useState<Mode>(() => {
    const last = localStorage.getItem(MODE_KEY);
    return isMode(last) ? last : 'markdown';
  });
  const [dirty, setDirty] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const canSave = useFeature('PATCH /sites/{site}/pages/{id}');
  const canPreview = useFeature('GET /sites/{site}/pages/{id}/draft');
  const touch = () => setDirty(true);

  useEffect(() => {
    if (!dirty) return;
    const allow = guardLeaving(() => confirm('What you typed is not saved. Leave this page anyway?'));
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    addEventListener('beforeunload', warn);
    return () => {
      allow();
      removeEventListener('beforeunload', warn);
    };
  }, [dirty]);

  const choose = (chosen: Mode) => {
    setMode(chosen);
    localStorage.setItem(MODE_KEY, chosen);
  };
  const names = Object.keys(page.terms);
  const others = Object.entries(page.fields).filter(([key]) => !OWN_FIELDS.includes(key.toLowerCase()));
  return (
    <form ref={form} class="editor" onInput={touch} onSubmit={(e) => e.preventDefault()}>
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
          {dirty ? 'Not saved' : ''}
        </span>
        <button class="main" disabled={!canSave || !dirty} title={canSave === false ? 'Saving isn’t available yet in this version of Javert' : undefined}>
          Save
        </button>
      </div>
      {canSave === false && <NotYet what="Saving" />}
      <div class="editor-main">
        <label class="title">
          <span class="hidden">Title</span>
          <input name="title" placeholder="Title" defaultValue={textOf(page.fields, 'title')} />
        </label>
        <div class={`panes ${mode}`}>
          {/* Hidden rather than taken away, so that it keeps its text and place. */}
          <div class="pane" hidden={mode === 'preview'}>
            <BodyEditor initial={page.body} />
          </div>
          <div class="pane preview" hidden={mode === 'markdown'}>
            {canPreview === false && <NotYet what="The preview" />}
          </div>
        </div>
      </div>
      <aside>
        <p>
          {page.archived && <span class="badge">archived</span>}
          <span class="quiet path">{page.path}</span>
          {page.kind !== 'page' && <span class="quiet"> ({KINDS[page.kind] ?? page.kind})</span>}
        </p>
        <label>
          <span>Date</span>
          <input name="date" defaultValue={textOf(page.fields, 'date')} placeholder="2026-01-31" />
        </label>
        <label>
          <span>Description</span>
          <textarea name="description" rows={3} defaultValue={textOf(page.fields, 'description')} />
        </label>
        {names.map((name) => (
          <TermsField key={name} site={site} page={page} taxonomy={name} label={taxonomyLabel(name, names)} touch={touch} />
        ))}
        <label>
          <span>Type</span>
          <input name="type" defaultValue={textOf(page.fields, 'type')} placeholder={page.type} />
        </label>
        <label>
          <span>Images, one on each line</span>
          <textarea name="images" rows={2} defaultValue={linesOf(page.fields, 'images')} />
        </label>
        <label class="check">
          <input type="checkbox" name="draft" defaultChecked={page.draft} />
          <span>Draft</span>
        </label>
        {others.length > 0 && (
          <details>
            <summary>Other settings of this page</summary>
            <dl class="facts">
              {others.map(([key, value]) => (
                <>
                  <dt>{key}</dt>
                  <dd>{typeof value === 'string' ? value : JSON.stringify(value)}</dd>
                </>
              ))}
            </dl>
          </details>
        )}
      </aside>
    </form>
  );
}

/** Finds a key of the front matter. As in Hugo, its case does not matter. */
function fieldOf(fields: Record<string, unknown>, name: string): unknown {
  return Object.entries(fields).find(([key]) => key.toLowerCase() === name)?.[1];
}

function textOf(fields: Record<string, unknown>, name: string): string {
  const value = fieldOf(fields, name);
  return value === undefined || value === null ? '' : typeof value === 'string' ? value : JSON.stringify(value);
}

function linesOf(fields: Record<string, unknown>, name: string): string {
  const value = fieldOf(fields, name);
  return Array.isArray(value) ? value.map((v) => (typeof v === 'string' ? v : JSON.stringify(v))).join('\n') : textOf(fields, name);
}

interface TermsFieldProps {
  site: Site;
  page: PageDetail;
  taxonomy: string;
  label: string;
  touch: () => void;
}

/** The page's terms in one taxonomy, which can be taken out and added. */
function TermsField({ site, page, taxonomy, label, touch }: TermsFieldProps) {
  const [chosen, setChosen] = useState(() => page.terms[taxonomy]!.map((t) => t.label));
  const [typed, setTyped] = useState('');
  const known = useLoad((signal) => allTerms(site.name, signal), [site.name]);
  const names = (known.data ?? [])
    .filter((t) => t.language === page.language && t.taxonomy.toLowerCase() === taxonomy.toLowerCase())
    .map((t) => t.name);
  const change = (next: string[]) => {
    setChosen(next);
    touch();
  };
  const add = () => {
    const name = typed.trim();
    if (name && !chosen.some((c) => c.toLowerCase() === name.toLowerCase())) change([...chosen, name]);
    setTyped('');
  };
  const listId = `terms-${taxonomy}`;
  return (
    <fieldset class="terms">
      <legend>{label}</legend>
      {chosen.map((name) => (
        <span class="chip" key={name}>
          {name}
          <button type="button" aria-label={`Take out ${name}`} onClick={() => change(chosen.filter((c) => c !== name))}>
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
