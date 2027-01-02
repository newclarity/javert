// Compares two texts line by line.

export interface DiffLine {
  kind: 'same' | 'out' | 'in';
  text: string;
}

/** Some lines that are left out, as nothing near them differs. */
export interface Gap {
  kind: 'gap';
  lines: number;
}

/** Above this, the middle of two texts is shown as all out and all in. */
const LARGEST = 4_000_000;
const AROUND = 3;

const linesOf = (text: string) => (text === '' ? [] : text.replace(/\r\n/g, '\n').replace(/\n$/, '').split('\n'));

/** Returns what turns before into after. */
export function diff(before: string, after: string): DiffLine[] {
  const a = linesOf(before);
  const b = linesOf(after);
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const same = (lines: string[]) => lines.map((text): DiffLine => ({ kind: 'same', text }));
  return [...same(a.slice(0, start)), ...middle(a.slice(start, a.length - end), b.slice(start, b.length - end)), ...same(a.slice(a.length - end))];
}

function middle(a: string[], b: string[]): DiffLine[] {
  const out = (text: string): DiffLine => ({ kind: 'out', text });
  const into = (text: string): DiffLine => ({ kind: 'in', text });
  if (a.length * b.length > LARGEST) return [...a.map(out), ...b.map(into)];
  // common[i * width + j] is how many lines the rests from i and j share.
  const width = b.length + 1;
  const common = new Uint32Array((a.length + 1) * width);
  for (let i = a.length - 1; i >= 0; i--) {
    for (let j = b.length - 1; j >= 0; j--) {
      common[i * width + j] = a[i] === b[j] ? common[(i + 1) * width + j + 1]! + 1 : Math.max(common[(i + 1) * width + j]!, common[i * width + j + 1]!);
    }
  }
  const lines: DiffLine[] = [];
  let [i, j] = [0, 0];
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      lines.push({ kind: 'same', text: a[i]! });
      i++;
      j++;
    } else if (j === b.length || (i < a.length && common[(i + 1) * width + j]! >= common[i * width + j + 1]!)) lines.push(out(a[i++]!));
    else lines.push(into(b[j++]!));
  }
  return lines;
}

/** Leaves out what is far from any difference. */
export function fold(lines: DiffLine[]): (DiffLine | Gap)[] {
  const near = new Uint8Array(lines.length);
  lines.forEach((line, i) => line.kind !== 'same' && near.fill(1, Math.max(0, i - AROUND), i + AROUND + 1));
  const folded: (DiffLine | Gap)[] = [];
  lines.forEach((line, i) => {
    const last = folded.at(-1);
    if (near[i]) folded.push(line);
    else if (last?.kind === 'gap') last.lines++;
    else folded.push({ kind: 'gap', lines: 1 });
  });
  return folded;
}
