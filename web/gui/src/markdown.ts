/** Writes a link to a file of the page, or shows it if it is an image. */
export function markdownFor(name: string, type: string): string {
  const text = (name.split('/').at(-1) ?? name).replace(/\.[^.]+$/, '').replaceAll('_', ' ').replaceAll(/[[\]\\]/g, '\\$&');
  // Spaces and brackets would end the address.
  const address = encodeURI(name).replaceAll('(', '%28').replaceAll(')', '%29').replaceAll('#', '%23').replaceAll('?', '%3F');
  return `${type.startsWith('image/') ? '!' : ''}[${text}](${address})`;
}
