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
  ["It isn't 12.50 €", "It isn't 14.50 €", "It isn't [-12.50-][+14.50+] €"],
  ["Our 👨‍👩‍👧 day 🇺🇦", "Our 👨‍👩‍👦 day 🇺🇸", "Our [-👨‍👩‍👧-][+👨‍👩‍👦+] day [-🇺🇦-][+🇺🇸+]"],
  ["हिन्दी में", "हिन्दू में", "[-हिन्दी-][+हिन्दू+] में"],
  ["ภาษาไทยง่าย", "ภาษาไทยยาก", "ภาษา​ไทย[-ง่าย-][+ยาก+]".replace("​", "")],
])("%j to %j", (before, after, want) => {
  expect(show(before, after)).toBe(want);
});

it("marks only what changed in a long text", () => {
  const paragraphs = (first: string, last: string) => [first, ...Array.from({ length: 60 }, (_, i) => `Paragraph ${i} ${"with quite a few words ".repeat(20)}`), last].join("\n");
  expect(wordDiff(paragraphs("One old start", "The old end"), paragraphs("One new start", "The new end")).filter((p) => p.kind !== "same")).toEqual([
    { kind: "old", text: "old" },
    { kind: "new", text: "new" },
    { kind: "old", text: "old" },
    { kind: "new", text: "new" },
  ]);
});

it("does not take long for two long texts without a word in common", () => {
  const text = (word: string) => Array.from({ length: 20_000 }, (_, i) => word + i).join(" ");
  expect(wordDiff(text("a"), text("b")).map((p) => p.kind)).toEqual(["old", "new"]);
});
