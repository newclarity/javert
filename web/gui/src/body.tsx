// The editor of a page's text. The form knows only what is in BodyEditorProps,
// so that another editor, such as a visual one, can take its place.
import { memo } from 'preact/compat';

export interface BodyEditorProps {
  /** The text to start with. Later changes to it are ignored. */
  initial: string;
}

/**
 * Edits the text as Markdown. The browser alone holds the text: nothing here
 * runs again for a key, however long the text is.
 */
export const BodyEditor = memo(
  ({ initial }: BodyEditorProps) => (
    <textarea class="body" name="body" aria-label="Text, in Markdown" defaultValue={initial} spellcheck />
  ),
  () => true,
);
