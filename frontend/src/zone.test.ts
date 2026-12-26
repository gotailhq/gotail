import { afterEach, expect, it } from "vitest";
import { dayRange, dayRangeLabel, startDay } from "./dayrange";
import { formatDateTime, formatMoment } from "./format";
import { momentAt, setZone, wallTime, zone } from "./zone";

afterEach(() => setZone());

it.each([
  ["America/New_York", "2026-12-28T09:00:00", "2026-12-28T14:00:00.000Z"],
  ["Asia/Kolkata", "2026-07-01T00:00:00", "2026-06-30T18:30:00.000Z"],
  ["Pacific/Kiritimati", "2027-01-01T00:15:00", "2026-12-31T10:15:00.000Z"],
  ["", "2026-07-01T09:00:00", "2026-07-01T06:00:00.000Z"], // the browser of the tests is in Kyiv
  ["Europe/Kyiv", "2026-03-29T04:00:00", "2026-03-29T01:00:00.000Z"], // the first moment of summer time, and of winter time
  ["America/New_York", "2026-11-01T02:00:00", "2026-11-01T07:00:00.000Z"],
  ["Europe/Kyiv", "2026-10-25T03:30:00", "2026-10-25T00:30:00.000Z"], // the first of the two, as with a Date
  ["America/New_York", "2026-11-01T01:30:00", "2026-11-01T05:30:00.000Z"],
  ["", "2026-10-25T03:30:00", new Date(2026, 9, 25, 3, 30).toISOString()],
])("reads and shows a time in %s", (name, wall, moment) => {
  setZone(name);
  expect(momentAt(wall).toISOString()).toBe(moment);
  expect(wallTime(new Date(moment))).toBe(wall);
});

it.each([
  ["Europe/Kyiv", "2026-03-29T03:30:00", "2026-03-29T04:30:00"],
  ["America/New_York", "2026-03-08T02:30:00", "2026-03-08T03:30:00"],
])("moves a time on that the clocks in %s leave out", (name, wall, moved) => {
  setZone(name);
  expect(wallTime(momentAt(wall))).toBe(moved);
});

it("is for all dates in the admin", () => {
  const late = "2026-12-28T23:30:00Z";
  setZone("Asia/Tokyo");
  expect([formatDateTime(late), formatMoment(late)].join()).toMatch(/29.*8:30.*Tuesday.*29.*8:30/);
  const today = dayRange(1, new Date(late));
  expect(today).toEqual({ start: "2026-12-28T15:00:00.000Z", end: "2026-12-29T15:00:00.000Z" });
  expect([startDay(today), dayRangeLabel(today, new Date(late))]).toEqual(["2026-12-29", "Today"]);
});

it("is that of the browser when the browser does not know the name", () => {
  setZone("Europe/Atlantis");
  expect(zone()).toBeUndefined();
});
