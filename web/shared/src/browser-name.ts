/** What to call this browser in the list of pairings. The user can change it. */
export function browserName(agent: string, brands: { brand: string }[] = []): string {
  const known: [RegExp, string][] = [
    [/\bEdg(e|A|iOS)?\//, 'Edge'],
    [/\bOPR\//, 'Opera'],
    [/\bVivaldi\//, 'Vivaldi'],
    [/\bFirefox\//, 'Firefox'],
    [/\bChrom(e|ium)\//, 'Chrome'],
    [/\bSafari\//, 'Safari'],
  ];
  // Some browsers call themselves another in the user agent, but not here.
  const brand = brands.map((b) => b.brand).find((b) => /^(Brave|Microsoft Edge|Opera|Vivaldi)$/.test(b));
  const name = brand ?? known.find(([pattern]) => pattern.test(agent))?.[1] ?? 'Browser';
  const system = /Mac OS X/.test(agent) ? 'macOS' : /Windows/.test(agent) ? 'Windows' : /Linux/.test(agent) ? 'Linux' : '';
  return system ? `${name} on ${system}` : name;
}

/** What to call the browser that this runs in. */
export function thisBrowser(): string {
  const { userAgentData } = navigator as { userAgentData?: { brands?: { brand: string }[] } };
  return browserName(navigator.userAgent, userAgentData?.brands);
}
