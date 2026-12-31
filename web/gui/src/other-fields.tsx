// The front matter of a page that has no place of its own in the form.
import { useState } from 'preact/hooks';
import type { PageDetail } from '@javert/shared/types';
import { isTaken, type FieldKind, type OtherField } from './changes';

const KINDS_TO_ADD: [FieldKind, string][] = [
  ['text', 'Text'],
  ['number', 'Number'],
  ['yes-no', 'Yes or no'],
  ['date', 'Date'],
  ['list', 'List'],
];

interface OtherFieldsProps {
  page: PageDetail;
  fields: OtherField[];
  set: (fields: OtherField[]) => void;
}

export function OtherFields({ page, fields, set }: OtherFieldsProps) {
  const [key, setKey] = useState('');
  const [kind, setKind] = useState<FieldKind>('text');
  const name = key.trim();
  const taken = name !== '' && isTaken(page, fields, name);
  const add = () => {
    if (!name || taken) return;
    set([...fields, { key: name, kind, text: kind === 'yes-no' ? 'true' : '' }]);
    setKey('');
  };
  return (
    <fieldset class="others">
      <legend>Other front matter</legend>
      {fields.map((f) => (
        <div key={f.key} class="other">
          <Value field={f} set={(text) => set(fields.map((o) => (o === f ? { ...f, text } : o)))} />
          <button type="button" aria-label={`Take out ${f.key}`} title="Take it out of the front matter" onClick={() => set(fields.filter((o) => o !== f))}>
            ×
          </button>
        </div>
      ))}
      {/* Until it is added, a new field is no edit. */}
      <div class="add-other" onInput={(e) => e.stopPropagation()}>
        <input
          aria-label="Name of a new field" placeholder="New field…" value={key}
          onInput={(e) => setKey(e.currentTarget.value)}
          onKeyDown={(e) => {
            if (e.key !== 'Enter') return;
            e.preventDefault();
            add();
          }}
        />
        <select aria-label="Kind of the new field" value={kind} onChange={(e) => setKind(e.currentTarget.value as FieldKind)}>
          {KINDS_TO_ADD.map(([k, label]) => <option key={k} value={k}>{label}</option>)}
        </select>
        <button type="button" disabled={!name || taken} onClick={add}>Add</button>
      </div>
      {taken && <p class="quiet">There is a field for “{name}” already.</p>}
    </fieldset>
  );
}

/** Lines that a text can have before it gets a larger field. */
const isLong = (text: string) => text.length > 60 || text.includes('\n');

function Value({ field, set }: { field: OtherField; set: (text: string) => void }) {
  const { key, kind, text } = field;
  if (kind === 'nested') {
    return (
      <div class="nested">
        <span>{key}</span>
        <code>{text}</code>
        <p class="quiet">This can only be edited in the file, with a text editor.</p>
      </div>
    );
  }
  if (kind === 'yes-no') {
    return (
      <label class="check">
        <input type="checkbox" checked={text === 'true'} onChange={(e) => set(String(e.currentTarget.checked))} />
        <span>{key}</span>
      </label>
    );
  }
  const input = (e: { currentTarget: { value: string } }) => set(e.currentTarget.value);
  return (
    <label>
      <span>{key}{kind === 'list' && ', one on each line'}</span>
      {kind === 'list' || isLong(text) ? (
        <textarea rows={kind === 'list' ? Math.min(6, Math.max(2, text.split('\n').length)) : 3} value={text} onInput={input} />
      ) : (
        <input value={text} onInput={input} inputMode={kind === 'number' ? 'decimal' : undefined} placeholder={kind === 'date' ? '2026-01-31' : undefined} />
      )}
    </label>
  );
}
