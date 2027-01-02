// The images and other files in a page's folder.
import { useEffect, useState } from 'preact/hooks';
import type { PageFile, SiteWrites } from '@javert/shared/writes';
import { sitePath } from '@javert/shared/api';
import { useFeature, useLoad } from './hooks';
import { getAll } from './lists';
import { markdownFor } from './markdown';
import { NotYet, Problem } from './parts';
import { noticeExpiry } from './session';

interface FilesProps {
  site: string;
  /** The page's own file. */
  path: string;
  writes: SiteWrites;
  id: number;
  insert: (markdown: string) => void;
  /** Puts an image in the page's list of images. */
  useImage: (name: string) => void;
  /** Called after a file changed, since that changes the page's folder. */
  changed: () => void;
}

function sizeOf(bytes: number): string {
  if (bytes < 1000) return `${bytes} bytes`;
  return bytes < 1e6 ? `${Math.round(bytes / 1000)} kB` : `${(bytes / 1e6).toFixed(1)} MB`;
}

/** Larger images are not fetched just to show them small. */
const MAX_THUMB = 5e6;

export function Files(props: FilesProps) {
  const there = useFeature('GET /sites/{site}/pages/{id}/files');
  if (there === null) return null;
  return there ? <FileList {...props} /> : <NotYet what="Adding images and files" />;
}

function FileList({ site, path, writes, id, insert, useImage, changed }: FilesProps) {
  const files = useLoad((signal) => getAll<PageFile>(sitePath(site, `/pages/${id}/files`), {}, signal), [site, id]);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  const run = async (work: () => Promise<unknown>) => {
    setBusy(true);
    setError(null);
    try {
      await work();
      changed();
    } catch (e) {
      noticeExpiry(e);
      setError(e);
    }
    // A change goes by what is in the list, so that has to be as it is now.
    await files.again();
    setBusy(false);
  };
  const upload = (chosen: File[]) =>
    run(async () => {
      for (const file of chosen) {
        const old = files.data?.find((f) => f.name === file.name);
        if (old && !confirm(`Replace ${file.name}?`)) continue;
        await writes.putFile(id, file, old?.etag);
      }
    });
  const remove = (file: PageFile) => {
    if (confirm(`Delete ${file.name}? You can undo it under History.`)) void run(() => writes.deleteFile(id, file));
  };
  // Only a page called index has a folder of its own.
  if (!/(^|\/)_?index\.[^/]+$/.test(path)) {
    return <p class="quiet">This page is a single file, without a folder for images.</p>;
  }
  return (
    // Files are saved at once, so changing them is no unsaved edit.
    <fieldset class="files" onInput={(e) => e.stopPropagation()}>
      <legend>Files</legend>
      <Problem error={files.error} again={files.again} />
      <ul>
        {files.data?.map((f) => (
          <li key={f.name}>
            {f.content_type.startsWith('image/') && f.size <= MAX_THUMB && <Thumb writes={writes} id={id} file={f} />}
            <span class="path">{f.name}</span> <span class="quiet">{sizeOf(f.size)}</span>
            <span class="row">
              <button type="button" onClick={() => insert(markdownFor(f.name, f.content_type))}>Put in text</button>
              {f.content_type.startsWith('image/') && <button type="button" onClick={() => useImage(f.name)}>Use as image</button>}
              <button type="button" disabled={busy} onClick={() => remove(f)}>Delete</button>
            </span>
          </li>
        ))}
      </ul>
      <label class="upload">
        <span>{busy ? 'Working…' : 'Add files'}</span>
        <input type="file" multiple disabled={busy}
          onChange={(e) => {
            const chosen = [...(e.currentTarget.files ?? [])];
            e.currentTarget.value = '';
            void upload(chosen);
          }} />
      </label>
      <Problem error={error} />
    </fieldset>
  );
}

/** Shows an image. The browser never opens it as a page, so that nothing in it can run. */
function Thumb({ writes, id, file }: { writes: SiteWrites; id: number; file: PageFile }) {
  const [url, setUrl] = useState('');
  useEffect(() => {
    const stop = new AbortController();
    let made = '';
    writes.fileBytes(id, file.name, stop.signal).then(
      (bytes) => {
        if (!stop.signal.aborted) setUrl((made = URL.createObjectURL(new Blob([bytes], { type: file.content_type }))));
      },
      () => {},
    );
    return () => {
      stop.abort();
      if (made) URL.revokeObjectURL(made);
    };
  }, [id, file.name, file.etag]);
  return url ? <img class="thumb" src={url} alt="" /> : null;
}
