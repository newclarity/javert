// Where a site goes in the list of sites. The service does the same to its own.

/** What the order needs to know of a site. */
export interface Placed {
  name: string;
  archived: boolean;
}

/** A change for one site. What is left out stays as it is. */
export interface Move {
  archived?: boolean;
  /** The name of the site to go ahead of, or null for the end. */
  before?: string | null;
}

/** Returns the list after a move. */
export function moved<T extends Placed>(list: T[], name: string, { archived, before }: Move): T[] {
  const site = list.find((s) => s.name === name);
  if (!site) return list;
  const now = archived === undefined ? site : { ...site, archived };
  if (before === undefined || before === name) return list.map((s) => (s === site ? now : s));
  const others = list.filter((s) => s !== site);
  const at = before === null ? -1 : others.findIndex((s) => s.name === before);
  return others.toSpliced(at < 0 ? others.length : at, 0, now);
}

/** Returns what undoes moves of one site, given the list from before them. */
export function undoOf(list: Placed[], name: string): Move {
  const at = list.findIndex((s) => s.name === name);
  return { archived: list[at]?.archived, before: list[at + 1]?.name ?? null };
}

/** The move that puts a site beside another one that is in the section where it goes. */
export function beside(list: Placed[], name: string, other: string, after: boolean): Move {
  const archived = list.find((s) => s.name === other)?.archived ?? false;
  const section = list.filter((s) => s.archived === archived && s.name !== name);
  const at = section.findIndex((s) => s.name === other) + (after ? 1 : 0);
  return { archived, before: section[at]?.name ?? null };
}

/** The move one step up or down in the site's own section, or null at its end. */
export function step(list: Placed[], name: string, by: 1 | -1): Move | null {
  const site = list.find((s) => s.name === name);
  const section = list.filter((s) => s.archived === site?.archived);
  const other = section[section.findIndex((s) => s.name === name) + by];
  return other ? beside(list, name, other.name, by > 0) : null;
}

export const sameOrder = (a: Placed[], b: Placed[]) => a.length === b.length && a.every((s, i) => s.name === b[i]!.name && s.archived === b[i]!.archived);
