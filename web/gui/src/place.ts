/** Where a place in a text is after the text was changed by someone else. */
export function placeIn(before: string, after: string, place: number): number {
  const shorter = Math.min(before.length, after.length);
  let start = 0;
  while (start < shorter && before[start] === after[start]) start++;
  if (place <= start) return place;
  let end = 0;
  while (end < shorter - start && before[before.length - 1 - end] === after[after.length - 1 - end]) end++;
  // After what was changed, or else at its start.
  return before.length - place <= end ? after.length - (before.length - place) : start;
}
