import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  daysLeft,
  extOf,
  fileSize,
  formatDateTime,
  formatMoment,
  humanizeContentType,
  initials,
  joinPath,
  relativeTime,
  slugify,
  titleFromFile,
} from "./format";

describe("relativeTime", () => {
  const now = new Date("2026-09-19T12:00:00Z");
  beforeEach(() => void vi.useFakeTimers({ now }));
  afterEach(() => void vi.useRealTimers());

  it.each([
    ["2026-09-19T12:00:30Z", "just now"], // the clock of the server is ahead
    ["2026-09-19T11:59:01Z", "just now"],
    ["2026-09-19T11:59:00Z", "1 minute ago"],
    ["2026-09-19T11:01:00Z", "59 minutes ago"],
    ["2026-09-19T11:00:00Z", "1 hour ago"],
    ["2026-09-18T12:00:01Z", "23 hours ago"],
    ["2026-09-18T12:00:00Z", "yesterday"],
    ["2026-09-17T12:00:00Z", "2 days ago"],
    ["2026-09-12T12:00:01Z", "6 days ago"],
    ["2026-09-12T12:00:00Z", "1 week ago"],
    ["2026-08-19T12:00:00Z", "1 month ago"],
    ["2025-09-18T12:00:00Z", "1 year ago"],
    ["no date", "no date"],
  ])("says of what was at %s: %s", (time, words) => {
    expect(relativeTime(time)).toBe(words);
  });

  it.each([
    ["2026-09-19T11:00:00Z", "any moment now"],
    ["2026-09-19T12:00:00Z", "any moment now"],
    ["2026-09-19T12:00:01Z", "in less than a minute"],
    ["2026-09-19T12:00:59Z", "in less than a minute"],
    ["2026-09-19T12:01:00Z", "in 1 minute"],
    ["2026-09-19T12:25:59Z", "in 25 minutes"],
    ["2026-09-19T13:59:59Z", "in 119 minutes"], // "in 1 hour" would be far from right
    ["2026-09-19T14:00:00Z", "in 2 hours"],
    ["2026-09-19T15:59:59Z", "in 3 hours"],
    ["2026-09-21T11:59:59Z", "in 47 hours"],
    ["2026-09-21T12:00:00Z", "in 2 days"],
    ["2026-10-03T11:59:59Z", "in 13 days"],
    ["2026-10-03T12:00:00Z", "in 2 weeks"],
    ["2026-10-24T12:00:00Z", "in 5 weeks"],
    ["2026-11-19T12:59:00Z", "in 8 weeks"],
    ["2026-11-19T13:00:00Z", "in 2 months"], // the clocks have changed in between
    ["2026-12-19T12:59:00Z", "in 2 months"],
    ["2026-12-19T13:00:00Z", "in 3 months"],
    ["2027-09-19T12:00:00Z", "in 12 months"],
    ["2095-09-18T12:00:00Z", "in 68 years"],
    ["no date", "no date"],
  ])("says of what is planned for %s: %s", (time, words) => {
    expect(relativeTime(time, true)).toBe(words);
  });

  it("counts months as the calendar does", () => {
    vi.setSystemTime(new Date(2027, 0, 31, 9));
    const until = (month: number, day: number) => relativeTime(new Date(2027, month - 1, day, 9).toISOString(), true);
    expect([until(3, 30), until(3, 31), until(4, 30), until(5, 31)]).toEqual(["in 8 weeks", "in 2 months", "in 2 months", "in 4 months"]);
  });

  it("never says that more time is left than there is", () => {
    const minutes = { minute: 1, hour: 60, day: 24 * 60, week: 7 * 24 * 60 };
    for (let left = 1; left < 59 * 24 * 60; left += 7) {
      const [, n, unit] = relativeTime(new Date(+now + left * 60_000).toISOString(), true).match(/^in (\d+) (minute|hour|day|week)s?$/)!;
      const said = Number(n) * minutes[unit as keyof typeof minutes];
      expect(said).toBeLessThanOrEqual(left);
      expect(said).toBeGreaterThan(left * 0.66);
    }
  });
});

describe("a time of the server", () => {
  afterEach(() => void vi.resetModules());

  it("is shown in the reader's own zone", () => {
    expect(formatDateTime("2026-03-14T09:05:00Z")).toMatch(/14.*2026.*11:05/);
    expect(formatMoment("2026-03-14T09:05:00Z")).toMatch(/Saturday.*14.*2026.*11:05/);
    expect(formatDateTime("no date")).toBe("no date");
  });

  it.each([
    ["en-GB", /^14 Mar 2026, 15:05$/, /^Saturday,? 14 March 2026 at 15:05$/, /^9:00$/],
    ["en-US", /^Mar 14, 2026, 3:05\sPM$/, /^Saturday, March 14, 2026 at 3:05\sPM$/, /^9:00\sAM$/],
    ["uk-UA", /^14 Mar 2026, 15:05$/, /^Saturday,? 14 March 2026 at 15:05$/, /^9:00$/],
    ["hi-IN", /^14 Mar 2026, 3:05\spm$/, /^Saturday,? 14 March 2026 at 0?3:05\spm$/, /^9:00\sam$/],
  ])("is in English in a browser for %s, which only says how it counts the hours", async (locale, short, long, nine) => {
    const { DateTimeFormat } = Intl;
    vi.spyOn(Intl, "DateTimeFormat").mockImplementation(function (of, options) {
      return new DateTimeFormat(of ?? locale, options);
    } as typeof DateTimeFormat);
    const format = await import("./format");
    vi.restoreAllMocks();
    expect(format.formatDateTime("2026-03-14T13:05:00Z")).toMatch(short);
    expect(format.formatMoment("2026-03-14T13:05:00Z")).toMatch(long);
    expect(format.formatTime(new Date(2026, 2, 14, 9), undefined)).toMatch(nine);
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
  ["/media/documents/menu.pdf", "PDF"],
  ["/media/documents/readme", "File"],
  ["https://files.example/documents/readme", "File"],
  ["https://files.example/documents/readme?key=a.b", "File"],
  ["https://files.example/documents/menu.pdf?until=12.30&key=a/b.c", "PDF"],
])("the type of %s is %s", (address, type) => {
  expect(extOf(address)).toBe(type);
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

it.each([
  [30 * 24 - 0.1, "30 days"], // deleted a moment ago
  [30 * 24 - 2, "29 days"],
  [46.9, "1 day"],
  [24, "1 day"],
  [23.5, "less than a day"],
  [-5, "less than a day"], // the server cleans up once a day
])("daysLeft of %d hours is %s", (hours, want) => {
  vi.useFakeTimers({ now: new Date("2026-09-19T12:00:00Z") });
  expect(daysLeft(new Date(Date.now() + hours * 3_600_000).toISOString())).toBe(want);
  vi.useRealTimers();
});
