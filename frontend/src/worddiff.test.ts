import { expect, it } from "vitest";
import { wordDiff } from "./worddiff";

const show = (before: string, after: string) => wordDiff(before, after).map(({ kind, text }) => ({ same: text, old: `[-${text}-]`, new: `[+${text}+]` })[kind]).join("");

it.each([
  ["", "", ""],
  ["one", "one", "one"],
  ["", "one two", "[+one two+]"],
  ["one two", "", "[-one two-]"],
  ["The first ferry of the day", "The last ferry of the day", "The [-first-][+last+] ferry of the day"],
  ["The first ferry leaves", "The last boat leaves", "The [-first ferry-][+last boat+] leaves"],
  ["At ten.", "At ten!", "At ten[-.-][+!+]"],
  ["a b c d", "b c d e", "[-a -]b c d[+ e+]"],
  ["One\nTwo", "One\nNew\nTwo", "One\n[+New\n+]Two"],
  ["Стара назва", "Нова назва", "[-Стара-][+Нова+] назва"],
  ["same same", "same", "same[- same-]"],
])("%j to %j", (before, after, want) => {
  expect(show(before, after)).toBe(want);
});

it("does not take long for two long texts without a word in common", () => {
  const text = (word: string) => Array.from({ length: 20_000 }, (_, i) => word + i).join(" ");
  expect(wordDiff(text("a"), text("b")).map((p) => p.kind)).toEqual(["old", "new"]);
});
