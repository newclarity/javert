// The editor of a page's text. The form knows only what is in BodyEditorProps
// and BodyHandle, so that another editor, such as a visual one, can take its
// place.
import { forwardRef, memo } from 'preact/compat';
import { useImperativeHandle, useRef } from 'preact/hooks';
import { placeIn } from './place';

export interface BodyHandle {
  /** The text as Markdown, with line feeds only. */
  text: () => string;
  /** Puts Markdown where the cursor is. */
  insert: (markdown: string) => void;
  /** Puts another text in place of all of it, and keeps the cursor at its words. That is no edit. */
  replace: (text: string) => void;
}

export interface BodyEditorProps {
  /** The text to start with. Later changes to it are ignored. */
  initial: string;
}

/**
 * Edits the text as Markdown. The browser alone holds the text: nothing here
 * runs again for a key, however long the text is.
 */
export const BodyEditor = memo(
  forwardRef<BodyHandle, BodyEditorProps>(({ initial }, handle) => {
    const area = useRef<HTMLTextAreaElement>(null);
    useImperativeHandle(handle, () => ({
      text: () => area.current!.value,
      insert: (markdown) => {
        const a = area.current!;
        a.setRangeText(markdown, a.selectionStart, a.selectionEnd, 'end');
        a.dispatchEvent(new Event('input', { bubbles: true }));
        a.focus();
      },
      replace: (text) => {
        const a = area.current!;
        const { value, selectionStart, selectionEnd, scrollTop } = a;
        a.value = text;
        a.setSelectionRange(placeIn(value, text, selectionStart), placeIn(value, text, selectionEnd));
        a.scrollTop = scrollTop;
      },
    }));
    return <textarea ref={area} class="body" aria-label="Text, in Markdown" defaultValue={initial} spellcheck />;
  }),
  () => true,
);
