export type DiffLine = { kind: 'same' | 'add' | 'del' | 'skip'; text: string };

const CONTEXT = 3;

/** A line diff with unchanged stretches folded away. */
export function diffLines(before: string, after: string): DiffLine[] {
  const a = before ? before.split('\n') : [];
  const b = after ? after.split('\n') : [];
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < a.length - start && end < b.length - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const x = a.slice(start, a.length - end);
  const y = b.slice(start, b.length - end);

  const out: DiffLine[] = a.slice(0, start).map((text) => ({ kind: 'same', text }));
  if (x.length * y.length > 4_000_000) {
    // Too large to align; show it as a whole replacement.
    out.push(...x.map((text): DiffLine => ({ kind: 'del', text })), ...y.map((text): DiffLine => ({ kind: 'add', text })));
  } else {
    const width = y.length + 1;
    const lcs = new Uint32Array((x.length + 1) * width);
    for (let i = x.length - 1; i >= 0; i--) {
      for (let j = y.length - 1; j >= 0; j--) {
        lcs[i * width + j] =
          x[i] === y[j] ? lcs[(i + 1) * width + j + 1] + 1 : Math.max(lcs[(i + 1) * width + j], lcs[i * width + j + 1]);
      }
    }
    let i = 0;
    let j = 0;
    while (i < x.length || j < y.length) {
      if (i < x.length && j < y.length && x[i] === y[j]) {
        out.push({ kind: 'same', text: x[i] });
        i++;
        j++;
      } else if (i < x.length && (j >= y.length || lcs[(i + 1) * width + j] >= lcs[i * width + j + 1])) {
        out.push({ kind: 'del', text: x[i++] });
      } else {
        out.push({ kind: 'add', text: y[j++] });
      }
    }
  }
  out.push(...a.slice(a.length - end).map((text): DiffLine => ({ kind: 'same', text })));

  const keep = new Set<number>();
  out.forEach((line, i) => {
    if (line.kind !== 'same') for (let k = i - CONTEXT; k <= i + CONTEXT; k++) keep.add(k);
  });
  const folded: DiffLine[] = [];
  out.forEach((line, i) => {
    if (keep.has(i)) folded.push(line);
    else if (folded.at(-1)?.kind !== 'skip') folded.push({ kind: 'skip', text: '…' });
  });
  return folded;
}
