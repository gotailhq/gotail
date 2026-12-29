import { expect, it } from "vitest";
import { complete, wrongWith } from "./address";

it.each([
  ["example.com", "https://example.com"],
  ["погода.укр/київ", "https://погода.укр/київ"],
  ["ตัวอย่าง.ไทย/ข่าว", "https://ตัวอย่าง.ไทย/ข่าว"],
  ["संगठन.भारत", "https://संगठन.भारत"],
  ["ada@example.com", "mailto:ada@example.com"],
  [" https://example.com/a b ", "https://example.com/a%20b"],
  ["example.com/50%-off", "https://example.com/50%25-off"],
  ["https://example.com/a%20b", "https://example.com/a%20b"],
  ["/about", "/about"],
  ["#prices", "#prices"],
  ["page:7#prices", "page:7#prices"],
  ["tel:+380441234567", "tel:+380441234567"],
])("%s becomes %s, which visitors can open", (typed, href) => {
  expect(complete(typed)).toBe(href);
  expect(wrongWith(href)).toBe("");
});

it.each(["ftp://example.com", "javascript:alert(1)", "page:prices", "https://"])("%s is refused", (typed) => {
  expect(wrongWith(complete(typed))).not.toBe("");
});
