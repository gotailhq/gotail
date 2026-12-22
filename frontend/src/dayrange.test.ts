import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { dayRange, dayRangeLabel, endDay, localBounds, matchesPreset, startDay } from "./dayrange";

const day = (month: number, date: number) => new Date(2026, month - 1, date);

beforeEach(() => void vi.useFakeTimers({ now: new Date(2026, 8, 19, 0, 7) }));
afterEach(() => void vi.useRealTimers());

describe("dayRange", () => {
  it("runs from local midnight to local midnight", () => {
    expect(dayRange(1)).toEqual({ start: day(9, 19).toISOString(), end: day(9, 20).toISOString() });
    expect(dayRange(1).start).toBe("2026-09-18T21:00:00.000Z");
  });

  it("counts today as one of the days", () => {
    expect(dayRange(7)).toEqual({ start: day(9, 13).toISOString(), end: day(9, 20).toISOString() });
    expect(dayRange(30)).toEqual({ start: day(8, 21).toISOString(), end: day(9, 20).toISOString() });
  });
});

describe("localBounds", () => {
  it("includes the last day, also across a month", () => {
    expect(localBounds(day(8, 30), day(9, 1))).toEqual({ start: day(8, 30).toISOString(), end: day(9, 2).toISOString() });
  });

  it("covers a day of 25 hours when the clock goes back", () => {
    const { start, end } = localBounds(day(10, 25), day(10, 25));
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
    ["5 Sep", () => localBounds(day(9, 5), day(9, 5))],
    ["From 5 Sep", () => ({ start: day(9, 5).toISOString() })],
    ["Until 5 Sep", () => ({ end: "2026-09-05" })],
  ])("says %s", (label, range) => {
    expect(dayRangeLabel(range())).toBe(label);
  });
});

it("takes no hand-picked range for a preset", () => {
  expect(matchesPreset(localBounds(day(9, 1), day(9, 3)))).toBeNull();
  expect(matchesPreset(dayRange(7))).toBe(7);
});
