// What the user chose about how pages look. It is in a cookie, as Javert can get
// another port when it restarts, and a browser keeps localStorage for each port,
// but cookies for all of them. Nothing secret may go here: other programs on
// this computer that have a web page can read it.
const PREFIX = 'javert-';
const YEAR = 365 * 24 * 60 * 60;

export function remember(name: string, value: string): void {
  document.cookie = `${PREFIX}${name}=${encodeURIComponent(value)}; path=/; max-age=${YEAR}; samesite=strict`;
}

export function recall(name: string): string | null {
  const start = `${PREFIX}${name}=`;
  const found = document.cookie.split('; ').find((c) => c.startsWith(start));
  return found ? decodeURIComponent(found.slice(start.length)) : null;
}
