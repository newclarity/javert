// What GitHub Pages needs in the DNS of a staging site, as far as its two settings tell.

export interface Cname {
  name: string;
  /** Null if the repository is not on GitHub, whose host the record would lead to. */
  target: string | null;
}

/** The owner of a repository on GitHub, or null if it is elsewhere. */
export function githubOwner(repository: string): string | null {
  return /^(?:git@github\.com:|(?:https|ssh):\/\/(?:[^@/]+@)?github\.com\/)([^/]+)\/[^/]+\/?$/i.exec(repository.trim())?.[1] ?? null;
}

/** The host name in a URL, or null if there is none. */
export function hostOf(url: string): string | null {
  return URL.canParse(url.trim()) ? new URL(url.trim()).hostname || null : null;
}

/** A name that the host of the site provides works without a record. */
export const isProvided = (host: string) => /\.(github\.io|pages\.dev)$/i.test(host);

/** Returns the record for a staging site, or null if it needs none, or if the URL has no host name yet. */
export function cnameFor(url: string, repository: string): Cname | null {
  const host = hostOf(url);
  if (!host || isProvided(host)) return null;
  const owner = githubOwner(repository);
  return { name: host, target: owner && `${owner.toLowerCase()}.github.io` };
}
