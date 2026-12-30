// The words that the pages use.

/** Hugo's own name for its first taxonomy. Javert calls its terms topics. */
const HUGO_CATEGORIES = 'categories';

/** What to call a taxonomy of a site. others are the site's taxonomies. */
export function taxonomyLabel(name: string, others: string[] = []): string {
  if (name.toLowerCase() !== HUGO_CATEGORIES) return capitalize(name);
  // A site can have both; then the user has to be able to tell them apart.
  return others.some((other) => other.toLowerCase() === 'topics') ? 'Topics (in categories)' : 'Topics';
}

export function capitalize(name: string): string {
  const words = name.replaceAll(/[-_]+/g, ' ').trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function count(n: number, one: string, many = `${one}s`): string {
  return `${n.toLocaleString()} ${n === 1 ? one : many}`;
}

/** Shows the day of a date as the file has it, without changing its time zone. */
export function day(date: string | null): string {
  if (!date) return '';
  return /^\d{4}-\d{2}-\d{2}/.exec(date)?.[0] ?? date;
}

export const KINDS: Record<string, string> = {
  page: 'Posts and pages',
  section: 'Section pages',
  taxonomy: 'Taxonomy pages',
  term: 'Term pages',
  home: 'Home page',
  resource: 'Files inside a page’s folder',
};
