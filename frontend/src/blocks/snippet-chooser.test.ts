import { expect, it } from "vitest";
import { inSentence } from "./snippet-chooser";

it.each([
  ["Authors", "authors"],
  ["Blog Posts", "blog posts"],
  ["FAQs", "FAQs"],
  ["Team FAQs", "team FAQs"],
  ["Замовлення Клієнтів", "замовлення клієнтів"],
  ["GmbH", "GmbH"],
])("writes %s as %s in a sentence", (name, written) => {
  expect(inSentence(name)).toBe(written);
});
