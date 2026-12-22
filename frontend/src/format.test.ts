import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  asText,
  excerpts,
  fileSize,
  formatDateTime,
  humanizeContentType,
  initials,
  joinPath,
  parseServerTime,
  slugify,
  timeAgo,
  titleFromFile,
} from "./format";

describe("timeAgo", () => {
  beforeEach(() => void vi.useFakeTimers({ now: new Date("2026-09-19T12:00:00Z") }));
  afterEach(() => void vi.useRealTimers());

  it.each([
    ["2026-09-19T12:00:30Z", "just now"],
    ["2026-09-19T11:59:01Z", "just now"],
    ["2026-09-19T11:59:00Z", "1 minute ago"],
    ["2026-09-19T11:01:00Z", "59 minutes ago"],
    ["2026-09-19T11:00:00Z", "1 hour ago"],
    ["2026-09-18T12:00:01Z", "23 hours ago"],
    ["2026-09-18T12:00:00Z", "yesterday"],
    ["2026-09-17T12:00:00Z", "2 days ago"],
    ["2026-09-12T12:00:01Z", "6 days ago"],
    ["2026-09-12T12:00:00Z", new Date(2026, 8, 12).toLocaleDateString()],
    ["no date", "no date"],
  ])("says for %s: %s", (time, words) => {
    expect(timeAgo(time)).toBe(words);
  });
});

describe("a time of the server", () => {
  it("is shown in the reader's own zone", () => {
    expect(formatDateTime("2026-03-14T09:05:00Z")).toMatch(/14.*2026.*11:05/);
    expect(formatDateTime("no date")).toBe("no date");
  });

  it.each([
    ["2026-03-14T09:00:00", "2026-03-14T09:00:00Z"],
    ["2026-03-14T09:00:00Z", "2026-03-14T09:00:00Z"],
    ["2026-03-14T09:00:00+02:00", "2026-03-14T09:00:00+02:00"],
    ["2026-03-14T09:00:00-0500", "2026-03-14T09:00:00-0500"],
    ["", ""],
  ])("without a zone counts as UTC: %s", (time, utc) => {
    expect(parseServerTime(time)).toBe(utc);
  });
});

it.each([
  ["demo.ArticlePage", "Article page"],
  ["root.RootPage", "Root page"],
  ["shop.v2.HTMLBlock", "Html block"],
  ["Page2Go", "Page2 go"],
  ["", ""],
])("the page type %s reads as %s", (type, words) => {
  expect(humanizeContentType(type)).toBe(words);
});

it.each([
  ["admin@example.com", "AD"],
  ["ada.lovelace@example.com", "AL"],
  ["Ada Lovelace", "AL"],
  ["x", "X"],
  ["", ""],
])("the initials of %s are %s", (name, letters) => {
  expect(initials(name)).toBe(letters);
});

it.each([
  ["My First Page!", "my-first-page"],
  ["  Crème   brûlée -- 2026 ", "creme-brulee-2026"],
  ["Don’t panic", "dont-panic"],
  ["Straße nach Łódź", "strasse-nach-lodz"],
  ["Съешь ещё булочек", "sesh-eshchyo-bulochek"],
  ["Київ і Львів: м'ята", "kyyiv-i-lviv-myata"],
  ["Καλημέρα", "kalimera"],
  ["!?", ""],
])("the slug of %s is %s", (title, slug) => {
  expect(slugify(title)).toBe(slug);
});

it.each([
  ["Old", "Old"],
  [true, "Yes"],
  [null, ""],
  [undefined, ""],
  [3, "3"],
  [{ type: "char", value: "<b>" }, '{"type":"char","value":"<b>"}'],
])("the stored value %j reads %s", (value, text) => {
  expect(asText(value)).toBe(text);
});

it("two long texts are cut to where they differ", () => {
  const same = "a".repeat(200);
  expect(excerpts("Old", "New")).toEqual(["Old", "New"]);
  expect(excerpts(`${same}Old`, `${same}New`)).toEqual([`…${"a".repeat(40)}Old`, `…${"a".repeat(40)}New`]);
  expect(excerpts(same, "")).toEqual([`${"a".repeat(160)}…`, ""]);
});

it.each([
  ["/", "about", "/about"],
  ["/blog/", "post", "/blog/post"],
  ["/blog", "", "/blog"],
  [undefined, "about", "/about"],
  [undefined, "", "/"],
])("a page below %s with the slug %s is at %s", (parent, slug, path) => {
  expect(joinPath(parent, slug)).toBe(path);
});

describe("the title of an upload", () => {
  const file = (name: string) => new File([], name);

  it.each([
    ["is the name of the file", "", file("summer.2026.jpg"), null, "summer.2026"],
    ["follows another file", "summer", file("winter.jpg"), file("summer.jpg"), "winter"],
    ["stays when somebody typed it", "Our summer", file("winter.jpg"), file("summer.jpg"), "Our summer"],
    ["goes with the file", "summer", null, file("summer.jpg"), ""],
  ])("%s", (_, title, now, before, want) => {
    expect(titleFromFile(title, now, before)).toBe(want);
  });
});

it.each([
  [0, "—"],
  [1023, "1023 B"],
  [1024, "1.0 KB"],
  [1536, "1.5 KB"],
  [10 * 1024, "10 KB"],
  [2.5 * 1024 ** 2, "2.5 MB"],
  [3 * 1024 ** 3, "3.0 GB"],
  [5000 * 1024 ** 3, "5000 GB"],
])("%d bytes read as %s", (bytes, size) => {
  expect(fileSize(bytes)).toBe(size);
});
