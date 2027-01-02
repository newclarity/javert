// Links to other sites that lead nowhere. Other sites are asked only when the
// user wants it.
import { useEffect, useState } from 'preact/hooks';
import { sitePath } from '@javert/shared/api';
import type { DeadLink, DeadLinks as Found, Site } from '@javert/shared/types';
import { useFeature, useLoad } from './hooks';
import { count } from './labels';
import { NotYet, Pager, Problem } from './parts';
import { linkTo } from './route';
import { api, noticeExpiry } from './session';

const LIMIT = 50;
const ASK_EVERY = 1500;

export function DeadLinks({ site }: { site: Site }) {
  const there = useFeature('POST /sites/{site}/check-links');
  if (there === null) return null;
  return (
    <section aria-label="Links to other sites">
      <h2>Links to other sites</h2>
      {there ? <Checked site={site} /> : <NotYet what="Checking links to other sites" />}
    </section>
  );
}

function Checked({ site }: { site: Site }) {
  const [offset, setOffset] = useState(0);
  const [starting, setStarting] = useState(false);
  const [error, setError] = useState<unknown>(null);
  const found = useLoad((signal) => api.get<Found>(sitePath(site.name, '/dead-links'), { limit: LIMIT, offset }, signal), [site.name, site.revision, site.version, offset]);
  const { data } = found;
  const running = data?.state === 'running';
  useEffect(() => {
    if (!running || found.loading) return;
    const timer = setTimeout(found.again, ASK_EVERY);
    return () => clearTimeout(timer);
  }, [running, found.loading]);

  const check = async () => {
    setStarting(true);
    setError(null);
    try {
      await api.send('POST', sitePath(site.name, '/check-links'));
      found.again();
    } catch (e) {
      noticeExpiry(e);
      setError(e);
    }
    setStarting(false);
  };
  if (!data) return <Problem error={found.error} again={found.again} />;
  return (
    <>
      <p class="quiet">
        Javert asks the other sites whether what yours links to is still there. They see that something called Javert asks,
        and this computer’s address, but not which page has the link. It can take many minutes. To have it done every day,
        put <code>external_links: daily</code> in the site’s <code>.javert/config.yaml</code>.
      </p>
      <div class="row">
        <button disabled={running || starting} onClick={check}>
          {running || starting ? 'Checking…' : 'Check now'}
        </button>
        <span aria-live="polite">{progressOf(data)}</span>
      </div>
      <Problem error={error ?? found.error} />
      {data.state === 'failed' && (
        <p class="problem" role="alert">
          <strong>The check did not work.</strong> {data.error}
        </p>
      )}
      {data.total > 0 && (
        <>
          <h3>{count(data.total, 'link')} that {data.total === 1 ? 'does' : 'do'} not work</h3>
          <ul class="dead-links">
            {data.items.map((link) => (
              <Dead key={link.url} site={site} link={link} />
            ))}
          </ul>
          <Pager total={data.total} offset={offset} limit={LIMIT} go={setOffset} />
        </>
      )}
      {data.total === 0 && data.state === 'done' && <p>All of them work, or their sites do not say.</p>}
    </>
  );
}

function progressOf({ state, finished, links_total: total, links_checked: checked }: Found): string {
  if (state === 'running') return total === 0 ? 'Starting…' : `${checked.toLocaleString()} of ${count(total, 'link')} checked`;
  return finished ? `Last checked ${new Date(finished).toLocaleString()}` : 'Not checked yet';
}

function Dead({ site, link }: { site: Site; link: DeadLink }) {
  const more = link.pages_total - link.pages.length;
  return (
    <li>
      <a class="path" href={link.url} target="_blank" rel="noopener noreferrer">
        {link.url}
      </a>
      <div class="quiet">
        {link.reason}, since {new Date(link.since).toLocaleDateString()}
      </div>
      <ul>
        {link.pages.map((p) => (
          <li key={p.url}>{p.id === null ? p.title || p.url : <a href={linkTo(['sites', site.name, 'pages', p.id])}>{p.title || p.path || p.url}</a>}</li>
        ))}
        {more > 0 && <li class="quiet">and {more.toLocaleString()} more</li>}
      </ul>
    </li>
  );
}
