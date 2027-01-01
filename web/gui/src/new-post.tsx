// Makes a new post or page, and opens it in the editor.
import { useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { List, SectionCount, Site } from '@javert/shared/types';
import { SiteWrites } from '@javert/shared/writes';
import { useFeature, useLoad } from './hooks';
import { NotYet, Problem } from './parts';
import { linkTo } from './route';
import { api, noticeExpiry } from './session';

export function NewPost({ site, reload }: { site: Site; reload: () => void }) {
  const there = useFeature('POST /sites/{site}/pages');
  const sections = useLoad((signal) => api.get<List<SectionCount>>(sitePath(site.name, '/sections'), {}, signal), [site.name, site.revision]);
  // The section with most pages is the likeliest.
  const usual = (sections.data?.items ?? []).toSorted((a, b) => b.current_pages - a.current_pages)[0]?.section ?? '';
  const [title, setTitle] = useState('');
  const [slug, setSlug] = useState('');
  const [section, setSection] = useState<string | null>(null);
  const [language, setLanguage] = useState(site.languages?.find((l) => l.default)?.name ?? '');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const several = (site.languages?.length ?? 0) > 1;

  const create = async (e: Event) => {
    e.preventDefault();
    const folder = (section ?? usual).trim();
    setBusy(true);
    setError(null);
    try {
      const page = await new SiteWrites(api, site.name).createPage({
        ...(folder && { section: folder }),
        ...(slug.trim() && { slug: slug.trim() }),
        ...(several && { language }),
        fields: { title: title.trim(), date: new Date().toISOString().replace(/\.\d+Z$/, 'Z') },
      });
      reload();
      location.replace(linkTo(['sites', site.name, 'pages', page.id]));
    } catch (e) {
      noticeExpiry(e);
      setError(e);
      setBusy(false);
    }
  };
  if (there === null) return null;
  if (!there) return <main><NotYet what="Making new posts" /></main>;
  return (
    <main class="slim">
      <h1>New post or page</h1>
      <form class="stack" onSubmit={create}>
        <label>
          <span>Title</span>
          <input name="title" value={title} onInput={(e) => setTitle(e.currentTarget.value)} required autofocus />
        </label>
        <label>
          <span>Section, which is its folder</span>
          <input name="section" list="sections" value={section ?? usual} onInput={(e) => setSection(e.currentTarget.value)} />
          <datalist id="sections">{sections.data?.items.map((s) => <option key={s.section} value={s.section} />)}</datalist>
        </label>
        <label>
          <span>Name in its address</span>
          <input name="slug" value={slug} placeholder="Made from the title" onInput={(e) => setSlug(e.currentTarget.value)} />
        </label>
        {several && (
          <label>
            <span>Language</span>
            <select value={language} onChange={(e) => setLanguage(e.currentTarget.value)}>
              {site.languages!.map((l) => <option key={l.name}>{l.name}</option>)}
            </select>
          </label>
        )}
        <p class="quiet">It starts as a draft, so it is not published until you say so.</p>
        <Problem error={error} />
        <button class="main" disabled={busy}>{busy ? 'Making it…' : 'Make it'}</button>
      </form>
    </main>
  );
}
