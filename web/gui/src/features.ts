// Finds out what this version of the service can do, from its own description
// of its requests, so that the pages never offer what it cannot do.
import { BASE_PATH } from '@javert/shared/api';

/** Returns the requests in an OpenAPI document, such as `GET /sites/{site}`. */
export function readRequests(document: string): Set<string> {
  const requests = new Set<string>();
  let path = '';
  let inPaths = false;
  for (const line of document.split('\n')) {
    if (/^\S/.test(line)) inPaths = line.startsWith('paths:');
    if (!inPaths) continue;
    const newPath = /^ {2}(\/\S*):\s*$/.exec(line);
    if (newPath) path = newPath[1]!;
    const method = /^ {4}(get|post|put|patch|delete):\s*$/.exec(line);
    if (method && path) requests.add(`${method[1]!.toUpperCase()} ${path}`);
  }
  return requests;
}

let known: Promise<Set<string>> | undefined;

export function requests(): Promise<Set<string>> {
  known ??= fetch(`${BASE_PATH}/openapi.yaml`, { credentials: 'omit' })
    .then((reply) => (reply.ok ? reply.text() : ''))
    .then(readRequests)
    .catch(() => {
      known = undefined;
      return new Set<string>();
    });
  return known;
}
