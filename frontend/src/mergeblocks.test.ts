import { expect, it } from "vitest";
import { mergeBlocks, originsOf } from "./mergeblocks";

const blocks = (words: string) => JSON.stringify({ items: words.split(" ").filter(Boolean).map((value) => ({ type: "text", value })) });
const wordsOf = (value: string) => JSON.parse(value).items.map((b: { value: string }) => b.value).join(" ");

it.each([
  ["nobody changed anything", "a b", "a b", "a b", "a b"],
  ["only I did", "a b", "a B c", "a b", "a B c"],
  ["only they did", "a b", "a b", "x b", "x b"],
  ["different blocks", "a b c", "A b c", "a b C", "A b C"],
  ["neighbours", "a b", "A b", "a B", "A B"],
  ["the same change", "a b c", "a X c", "a X c", "a X c"],
  ["one adds, the other changes", "a b", "a b c d", "A b", "A b c d"],
  ["one removes, the other changes", "a b c", "a b", "A b c", "A b"],
  ["both add elsewhere", "a b", "x a b", "a b y", "x a b y"],
  ["both add in the same place", "a b", "a x b", "a y y b", "a x y y b"],
  ["they add next to what I change", "a b", "a B", "a b c", "a B c"],
  ["I add around what they remove", "a b", "a x b y", "a", "a x y"],
  ["they add next to neighbours that both change", "a b", "a B", "A b c", "A B c"],
  ["one moves a block, the other adds one", "a b c", "c a b", "a b c d", "c a b d"],
  ["I move a block to the end, they another one to the front", "a b c d", "b c d a", "c a b d", "c b d a"],
  ["I move what they edit", "a b c d", "b c d a", "A b c d", "b c d A"],
  ["I edit what they move", "a b c d", "a B c d", "a c d b", "a c d B"],
  ["I add next to what they move", "a b c d", "a x b c d", "b c d a", "b c d a x"],
  ["they empty it and I do nothing", "a b", "a b", "", ""],
  ["out of nothing", "", "a", "", "a"],
])("joins the blocks when %s", (_, base, mine, theirs, want) => {
  const { value, clash } = mergeBlocks(blocks(base), blocks(mine), blocks(theirs));
  expect([wordsOf(value), clash]).toEqual([want, false]);
});

it.each([
  ["both change a block", "a b c", "a X c", "a Y C", "a X C"],
  ["I change what they remove", "a b c", "a X c", "a c", "a X c"],
  ["I split what they change", "a b c", "a b1 b2 c", "a B c", "a b1 b2 c"],
  ["both move a block", "a b c d", "b c a d", "b c d a", "b c a d"],
  ["I remove what they move", "a b c d", "b c d", "b c d a", "b c d"],
  ["they remove what I move", "a b c d", "b c d a", "b c d", "b c d a"],
])("uses mine and says so when %s", (_, base, mine, theirs, want) => {
  const { value, clash } = mergeBlocks(blocks(base), blocks(mine), blocks(theirs));
  expect([wordsOf(value), clash]).toEqual([want, true]);
});

it("does not take another order of the keys for a change", () => {
  const card = (author: string, sorted: boolean) =>
    JSON.stringify({ items: [{ type: "card", value: sorted ? { author, body: "Text", title: "One" } : { title: "One", body: "Text", author } }, { type: "text", value: sorted ? "a" : "A" }] });
  const { value, clash } = mergeBlocks(card("Tom", false), JSON.stringify({ items: [...JSON.parse(card("Tom", false)).items, { type: "text", value: "x" }] }), card("Ines", true));
  expect(JSON.parse(value).items.map((b: { value: any }) => b.value.author ?? b.value)).toEqual(["Ines", "a", "x"]);
  expect(clash).toBe(false);
});

it("does not take a chosen number that the server has stored for a change, but an empty one", () => {
  const menus = (...levels: unknown[]) => JSON.stringify({ items: levels.map((level) => ({ type: "menu", value: { level, days: [level] } })) });
  const levelsOf = (value: string) => JSON.parse(value).items.map((b: { value: any }) => String(b.value.level)).join(" ");
  const { value, clash } = mergeBlocks(menus(1, 5), menus("2", 5, "3"), menus(2, 5, 3, 4)); // I have chosen the 2 and added the 3, and then they came with the 4
  expect([levelsOf(value), clash]).toEqual(["2 5 3 4", false]);
  expect(levelsOf(mergeBlocks(menus(null, 1), menus(0, 1), menus(null, 2)).value)).toEqual("0 2");
});

it("knows a block again after it was edited or moved", () => {
  const items = (words: string) => JSON.parse(blocks(words)).items;
  expect(originsOf(items("a b c d"), items("b C d a new"))).toEqual([1, 2, 3, 0, -1]);
  expect(originsOf(items("a b c"), items("a B c d"))).toEqual([0, 1, 2, -1]);
  expect(originsOf(items(""), items("a"))).toEqual([-1]);
});

it("never loses a change without saying so", () => {
  let seed = 7;
  const random = (n: number) => (seed = (seed * 48271) % 2147483647) % n;
  const edit = (words: string[], who: string) => {
    const out = [...words];
    for (let n = 1 + random(3); n > 0; n--) {
      const at = random(out.length + 1);
      if (random(4) === 0) out.splice(random(out.length), 0, ...out.splice(at, 1));
      else if (random(3) === 0) out.splice(at, 0, `${who}${n}`);
      else if (random(2) === 0) out.splice(at, 1);
      else if (at < out.length) out[at] = `${who}${n}`;
    }
    return out;
  };
  for (let round = 0; round < 5000; round++) {
    const base = Array.from({ length: random(7) }, (_, i) => `b${i}`);
    const [mine, theirs] = [edit(base, "m"), edit(base, "t")];
    const { value, clash } = mergeBlocks(blocks(base.join(" ")), blocks(mine.join(" ")), blocks(theirs.join(" ")));
    const merged = wordsOf(value).split(" ").filter(Boolean);
    const story = `${base} | ${mine} | ${theirs} => ${merged}`;
    for (const word of mine) if (word.startsWith("m")) expect(merged, story).toContain(word);
    for (const word of base) expect(merged.filter((other: string) => other === word).length, story).toBeLessThan(2);
    if (clash) continue;
    for (const word of theirs) if (word.startsWith("t")) expect(merged, story).toContain(word);
    for (const word of base) expect(merged.includes(word), story).toBe(mine.includes(word) && theirs.includes(word));
  }
});
