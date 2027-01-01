// Drags the sites in their list, with a mouse anywhere on one, and with a finger
// or a pen by its handle, as elsewhere that scrolls the page.
import { useEffect, useRef, useState } from 'preact/hooks';
import { beside, type Move, type Placed } from './order';

/** How far the pointer goes before it is a drag and no click. */
const SLACK = 6;
/** How near the edge of the window scrolls it, and how fast. */
const EDGE = 70;
const SPEED = 12;

export interface Drag {
  name: string;
  /** How far it went, to draw it there. */
  x: number;
  y: number;
  /** Where it would go now, or null if it would stay. */
  move: Move | null;
  /** The site beside which a line shows that, if there is one. */
  mark: { name: string; after: boolean } | null;
  /** The section that it would go to. */
  into: string | null;
}

/**
 * Returns the drag that goes on, and what starts one. A site is an element with
 * data-site, and a section has data-section: "active" or "archived".
 */
export function useDrag(list: Placed[], cards: boolean, drop: (name: string, move: Move) => void) {
  const [drag, setDrag] = useState<Drag | null>(null);
  const now = useRef({ list, cards, drop });
  now.current = { list, cards, drop };
  const stop = useRef(() => {});
  useEffect(() => () => stop.current(), []);

  const start = (e: PointerEvent, name: string) => {
    const on = e.target as Element;
    const handle = on.closest('.grip');
    if (e.button !== 0 || !e.isPrimary || (!handle && (e.pointerType !== 'mouse' || on.closest('button')))) return;
    const from = { x: e.clientX, y: e.clientY + scrollY };
    let at = { x: e.clientX, y: e.clientY };
    let current: Drag | null = null;
    let timer = 0;

    const follow = () => {
      const { list, cards } = now.current;
      const under = document.elementFromPoint(at.x, at.y);
      const site = under?.closest<HTMLElement>('[data-site]');
      const section = under?.closest<HTMLElement>('[data-section]')?.dataset.section ?? null;
      const own = list.find((s) => s.name === name)?.archived ? 'archived' : 'active';
      const next: Drag = { name, x: at.x - from.x, y: at.y + scrollY - from.y, move: null, mark: null, into: section };
      if (site) {
        const box = site.getBoundingClientRect();
        const after = cards ? at.x > box.x + box.width / 2 : at.y > box.y + box.height / 2;
        next.mark = { name: site.dataset.site!, after };
        next.move = beside(list, name, next.mark.name, after);
      } else if (section && section !== own) {
        next.move = { archived: section === 'archived' };
      } else if (section && current?.into === section) {
        // Between two sites the last place still counts.
        next.mark = current.mark;
        next.move = current.move;
      }
      current = next;
      setDrag(next);
    };
    const onMove = (e: PointerEvent) => {
      if (e.pointerId !== pointer) return;
      at = { x: e.clientX, y: e.clientY };
      if (!current && Math.hypot(at.x - from.x, at.y + scrollY - from.y) < SLACK) return;
      if (!current) {
        document.documentElement.classList.add('dragging');
        timer = window.setInterval(() => {
          const by = at.y < EDGE ? -SPEED : at.y > innerHeight - EDGE ? SPEED : 0;
          const was = scrollY;
          if (by) scrollBy(0, by);
          if (scrollY !== was) follow();
        }, 16);
      }
      follow();
    };
    const end = () => {
      clearInterval(timer);
      document.documentElement.classList.remove('dragging');
      removeEventListener('pointermove', onMove);
      removeEventListener('pointerup', onUp);
      removeEventListener('pointercancel', onCancel);
      removeEventListener('keydown', onKey, true);
      stop.current = () => {};
      setDrag(null);
    };
    const onUp = (e: PointerEvent) => {
      if (e.pointerId !== pointer) return;
      const done = current;
      end();
      if (!done) return;
      // The end of a drag is no click on what is there.
      // Only the browser's own click is meant, not one that a script
      // makes: the timer can be late when the page is busy.
      const swallow = (e: Event) => {
        if (!e.isTrusted) return;
        e.preventDefault();
        e.stopPropagation();
      };
      addEventListener('click', swallow, { capture: true });
      setTimeout(() => removeEventListener('click', swallow, { capture: true }));
      if (done.move) now.current.drop(name, done.move);
    };
    const onCancel = (e: PointerEvent) => e.pointerId === pointer && end();
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape' || !current) return;
      e.stopPropagation();
      end();
    };
    const pointer = e.pointerId;
    stop.current();
    stop.current = end;
    addEventListener('pointermove', onMove);
    addEventListener('pointerup', onUp);
    addEventListener('pointercancel', onCancel);
    addEventListener('keydown', onKey, true);
  };
  return { drag, start };
}
