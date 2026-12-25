export type Part = { kind: "same" | "old" | "new"; text: string };

const MAX_CELLS = 4_000_000;

const segments = new Intl.Segmenter(undefined, { granularity: "word" });

export const wordsOf = (text: string) => Array.from(segments.segment(text), (s) => s.segment);
const linesOf = (text: string) => text.match(/[^\n]*\n|[^\n]+$/g) ?? [];

// wordDiff looks only into the lines that changed, so that a long text does not reach MAX_CELLS.
export function wordDiff(before: string, after: string): Part[] {
  const out: Part[] = [];
  let [old, now] = ["", ""];
  for (const part of [...compare(linesOf(before), linesOf(after)), { kind: "same", text: "" } as Part]) {
    if (part.kind === "old") old += part.text;
    else if (part.kind === "new") now += part.text;
    else {
      out.push(...compare(wordsOf(old), wordsOf(now)), part);
      [old, now] = ["", ""];
    }
  }
  return tidy(out);
}

function compare(a: string[], b: string[]): Part[] {
  let start = 0;
  while (start < a.length && a[start] === b[start]) start++;
  let end = 0;
  while (end < Math.min(a.length, b.length) - start && a[a.length - 1 - end] === b[b.length - 1 - end]) end++;
  const old = a.slice(start, a.length - end);
  const now = b.slice(start, b.length - end);
  return [{ kind: "same", text: a.slice(0, start).join("") }, ...alongLongestCommon(old, now), { kind: "same", text: end ? a.slice(-end).join("") : "" }];
}

function alongLongestCommon(a: string[], b: string[]): Part[] {
  const pairs = (a.length + 1) * (b.length + 1) > MAX_CELLS ? [] : commonOf(a, b);
  const parts: Part[] = [];
  let [i, j] = [0, 0];
  for (const [nextI, nextJ] of [...pairs, [a.length, b.length]]) {
    parts.push({ kind: "old", text: a.slice(i, nextI).join("") }, { kind: "new", text: b.slice(j, nextJ).join("") }, { kind: "same", text: a[nextI] ?? "" });
    [i, j] = [nextI + 1, nextJ + 1];
  }
  return parts;
}

// commonOf finds the longest list that is in both, in order, as pairs of their positions.
export function commonOf(a: string[], b: string[]): [number, number][] {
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

// tidy joins neighbours, and a space between two changed words to both of them.
function tidy(parts: Part[]): Part[] {
  const out: Part[] = [];
  let [old, now] = ["", ""];
  const flush = () => {
    if (old) out.push({ kind: "old", text: old });
    if (now) out.push({ kind: "new", text: now });
    [old, now] = ["", ""];
  };
  parts = parts.filter((p) => p.text);
  parts.forEach(({ kind, text }, i) => {
    if (kind === "old") old += text;
    else if (kind === "new") now += text;
    else if (/^[^\S\n]+$/.test(text) && old && now && parts[i + 1] && parts[i + 1].kind !== "same") {
      old += text;
      now += text;
    } else {
      flush();
      const last = out.at(-1);
      if (last?.kind === "same") last.text += text;
      else out.push({ kind, text });
    }
  });
  flush();
  return out;
}
