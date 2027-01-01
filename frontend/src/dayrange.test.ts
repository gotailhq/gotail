import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { boundsOf, dayRange, dayRangeLabel, endDay, matchesPreset, startDay } from "./dayrange";

const day = (month: number, date: number) => new Date(2026, month - 1, date);

beforeEach(() => void vi.useFakeTimers({ now: new Date(2026, 8, 19, 0, 7) }));
afterEach(() => void vi.useRealTimers());

describe("dayRange", () => {
  it("runs from midnight to midnight", () => {
    expect(dayRange(1)).toEqual({ start: day(9, 19).toISOString(), end: day(9, 20).toISOString() });
    expect(dayRange(1).start).toBe("2026-09-18T21:00:00.000Z");
  });

  it("counts today as one of the days", () => {
    expect(dayRange(7)).toEqual({ start: day(9, 13).toISOString(), end: day(9, 20).toISOString() });
    expect(dayRange(30)).toEqual({ start: day(8, 21).toISOString(), end: day(9, 20).toISOString() });
  });
});

describe("boundsOf", () => {
  it("includes the last day, also across a month", () => {
    expect(boundsOf("2026-08-30", "2026-09-01")).toEqual({ start: day(8, 30).toISOString(), end: day(9, 2).toISOString() });
  });

  it("covers a day of 25 hours when the clock goes back", () => {
    const { start, end } = boundsOf("2026-10-25", "2026-10-25");
    expect((Date.parse(end!) - Date.parse(start!)) / 3_600_000).toBe(25);
  });
});

describe("startDay and endDay", () => {
  it("name the first and the last day inside the range", () => {
    expect([startDay(dayRange(1)), endDay(dayRange(1))]).toEqual(["2026-09-19", "2026-09-19"]);
    expect([startDay(dayRange(7)), endDay(dayRange(7))]).toEqual(["2026-09-13", "2026-09-19"]);
  });

  it("take plain days as they are and ignore what is no date", () => {
    expect([startDay({ start: "2026-09-01" }), endDay({ end: "2026-09-03" })]).toEqual(["2026-09-01", "2026-09-03"]);
    expect([startDay({ start: "not a timestamp" }), endDay({})]).toEqual([undefined, undefined]);
  });
});

describe("dayRangeLabel", () => {
  it.each([
    ["Today", dayRange.bind(null, 1)],
    ["Last 7 days", dayRange.bind(null, 7)],
    ["Last 30 days", dayRange.bind(null, 30)],
    ["Any dates", () => ({})],
    ["1 Sep – 3 Sep", () => ({ start: "2026-09-01", end: "2026-09-03" })],
    ["5 Sep", () => boundsOf("2026-09-05", "2026-09-05")],
    ["From 5 Sep", () => ({ start: day(9, 5).toISOString() })],
    ["Until 5 Sep", () => ({ end: "2026-09-05" })],
    ["1 Jan – 31 Dec 2025", () => ({ start: "2025-01-01", end: "2025-12-31" })],
    ["20 Dec 2025 – 5 Jan 2026", () => ({ start: "2025-12-20", end: "2026-01-05" })],
    ["1 May 2019 – 1 May 2020", () => ({ start: "2019-05-01", end: "2020-05-01" })],
    ["5 Sep 2025", () => boundsOf("2025-09-05", "2025-09-05")],
    ["From 5 Sep 2025", () => ({ start: "2025-09-05" })],
    ["Until 5 Jan 2027", () => ({ end: "2027-01-05" })],
  ])("says %s", (label, range) => {
    expect(dayRangeLabel(range())).toBe(label);
  });
});

it("takes no hand-picked range for a preset", () => {
  expect(matchesPreset(boundsOf("2026-09-01", "2026-09-03"))).toBeNull();
  expect(matchesPreset(dayRange(7))).toBe(7);
});
