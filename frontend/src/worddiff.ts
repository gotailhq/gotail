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
  const width = b.length + 1;
  if ((a.length + 1) * width > MAX_CELLS) return [{ kind: "old", text: a.join("") }, { kind: "new", text: b.join("") }];
  const common = new Uint32Array((a.length + 1) * width);
  for (let i = a.length - 1; i >= 0; i--)
    for (let j = b.length - 1; j >= 0; j--)
      common[i * width + j] = a[i] === b[j] ? common[(i + 1) * width + j + 1] + 1 : Math.max(common[(i + 1) * width + j], common[i * width + j + 1]);
  const parts: Part[] = [];
  let [i, j] = [0, 0];
  while (i < a.length || j < b.length) {
    if (i < a.length && j < b.length && a[i] === b[j]) {
      parts.push({ kind: "same", text: a[i] });
      i++;
      j++;
    } else if (j >= b.length || (i < a.length && common[(i + 1) * width + j] >= common[i * width + j + 1])) parts.push({ kind: "old", text: a[i++] });
    else parts.push({ kind: "new", text: b[j++] });
  }
  return parts;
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
