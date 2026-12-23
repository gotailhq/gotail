import { parseStreamValue, serializeStreamItems } from "./blocks/streamfield";

// matches tells where each block of a is in b, or -1: as many as are still in order.
function matches(a: string[], b: string[]): number[] {
  const best = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--) best[i][j] = a[i] === b[j] ? best[i + 1][j + 1] + 1 : Math.max(best[i + 1][j], best[i][j + 1]);
  const at = a.map(() => -1);
  for (let i = 0, j = 0; i < a.length && j < b.length; )
    if (a[i] === b[j]) at[i++] = j++;
    else if (best[i + 1][j] >= best[i][j + 1]) i++;
    else j++;
  return at;
}

// editOf is what became of every block (null: gone), and what was added before each and at the end.
function editOf(was: string[], next: string[]) {
  const at = matches(was, next);
  const now: (string | null)[] = [...was];
  const added = Array.from({ length: was.length + 1 }, (): string[] => []);
  let [i, j] = [0, 0];
  for (let n = 0; n <= was.length; n++) {
    if (at[n] === -1) continue;
    const end = at[n] ?? next.length;
    for (; i < n; i++) now[i] = j < end ? next[j++] : null;
    added[n] = next.slice(j, end);
    [i, j] = [n + 1, end + 1];
  }
  return { now, added };
}

// mergeBlocks takes the changes of both. Where both changed a block, mine wins and clash is true.
export function mergeBlocks(base: string, mine: string, theirs: string): { value: string; clash: boolean } {
  if (mine === base) return { value: theirs, clash: false };
  if (theirs === base || theirs === mine) return { value: mine, clash: false };
  const [was, ours, others] = [base, mine, theirs].map((v) => parseStreamValue(v).map((item) => JSON.stringify(item)));
  const [a, b] = [editOf(was, ours), editOf(was, others)];
  const out = [];
  let clash = false;
  for (let n = 0; n <= was.length; n++) {
    out.push(...a.added[n]);
    if (a.added[n].join() !== b.added[n].join()) out.push(...b.added[n]);
    if (n === was.length) break;
    clash ||= a.now[n] !== was[n] && b.now[n] !== was[n] && a.now[n] !== b.now[n];
    out.push(a.now[n] === was[n] ? b.now[n] : a.now[n]);
  }
  return { value: serializeStreamItems(out.flatMap((item) => (item === null ? [] : JSON.parse(item)))), clash };
}
