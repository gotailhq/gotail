import { parseStreamValue, serializeStreamItems, type StreamItem } from "./blocks/streamfield";

// The browser and the server write the keys of a block in different orders.
const inOrder = (_: string, v: unknown) =>
  v && typeof v === "object" && !Array.isArray(v) ? Object.fromEntries(Object.entries(v).sort(([a], [b]) => (a < b ? -1 : 1))) : v;
const textOf = (item: StreamItem) => JSON.stringify(item, inOrder);

function matches(a: string[], b: string[]): [number, number][] {
  const best = Array.from({ length: a.length + 1 }, () => new Uint32Array(b.length + 1));
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--) best[i][j] = a[i] === b[j] ? best[i + 1][j + 1] + 1 : Math.max(best[i + 1][j], best[i][j + 1]);
  const pairs: [number, number][] = [];
  for (let i = 0, j = 0; i < a.length && j < b.length; )
    if (a[i] === b[j]) pairs.push([i++, j++]);
    else if (best[i + 1][j] >= best[i][j + 1]) i++;
    else j++;
  return pairs;
}

// trace tells which block of was each block of next is, or -1 for a new one, and which have moved. Those
// between the same two neighbours have been edited there.
function trace(was: string[], next: string[]) {
  const from = next.map(() => -1);
  const left = new Set(was.keys());
  const take = (i: number, j: number) => {
    from[j] = i;
    left.delete(i);
  };
  const pairs = matches(was, next);
  for (const [i, j] of pairs) take(i, j);
  const moved = new Set<number>();
  next.forEach((text, j) => {
    const i = from[j] === -1 ? [...left].find((i) => was[i] === text) : undefined;
    if (i === undefined) return;
    take(i, j);
    moved.add(i);
  });
  let [i, j] = [0, 0];
  for (const [nextI, nextJ] of [...pairs, [was.length, next.length]]) {
    const gone = [...left].filter((n) => n >= i && n < nextI);
    for (; j < nextJ && gone.length > 0; j++) if (from[j] === -1) take(gone.shift()!, j);
    [i, j] = [nextI + 1, nextJ + 1];
  }
  return { from, moved };
}

export const originsOf = (was: StreamItem[], next: StreamItem[]) => trace(was.map(textOf), next.map(textOf)).from;

// mergeBlocks takes the changes of both. Where both did something to a block, mine wins and clash is true.
export function mergeBlocks(base: string, mine: string, theirs: string): { value: string; clash: boolean } {
  const [was, ours, others] = [base, mine, theirs].map((v) => parseStreamValue(v).map((item) => ({ item, text: textOf(item) })));
  const texts = (list: typeof was) => list.map((b) => b.text);
  const same = (a: typeof was, b: typeof was) => a.length === b.length && a.every((block, i) => block.text === b[i].text);
  if (same(ours, was)) return { value: theirs, clash: false };
  if (same(others, was) || same(others, ours)) return { value: mine, clash: false };
  const [a, b] = [trace(texts(was), texts(ours)), trace(texts(was), texts(others))];
  const theirPlace = new Map(b.from.map((i, j) => [i, j]));
  let clash = was.some(({ text }, i) => !a.from.includes(i) && theirPlace.has(i) && (b.moved.has(i) || others[theirPlace.get(i)!].text !== text));
  // Their list, without what I removed or moved. Mine then go behind the block that they follow.
  const out = others.map((block, j) => ({ ...block, from: b.from[j] })).filter(({ from }) => from === -1 || (a.from.includes(from) && !a.moved.has(from)));
  let at = 0;
  ours.forEach((block, j) => {
    const from = a.from[j];
    const isMoved = a.moved.has(from);
    const isEdited = from >= 0 && block.text !== was[from].text;
    const there = from >= 0 && !isMoved ? out.findIndex((other) => other.from === from) : -1;
    if (there >= 0) {
      const { text } = out[there];
      clash ||= isEdited && text !== was[from].text && text !== block.text;
      if (isEdited) out[there] = { ...block, from };
      at = there + 1;
      return;
    }
    if (from >= 0 && !isMoved && !isEdited) return; // they removed it
    if (from === -1 && out[at]?.from === -1 && out[at].text === block.text) return void at++; // both added it
    clash ||= from >= 0 && (!theirPlace.has(from) || b.moved.has(from));
    out.splice(at++, 0, { ...(isMoved && theirPlace.has(from) ? others[theirPlace.get(from)!] : block), from });
  });
  return { value: serializeStreamItems(out.map(({ item }) => item)), clash };
}
