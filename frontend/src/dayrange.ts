// Date ranges for the admin's date filter. The bounds are timestamps at midnight in the zone of the
// admin, because the API reads a bare day in UTC.

import { momentAt, wallTime } from "./zone";

// DayRange runs from midnight of the first day to midnight after the last one.
// The last day to show is endDay(range), never end. A missing side is unbounded.
export type DayRange = { start?: string; end?: string };

// DateRangeDays is how many days a preset covers, counting today.
export type DateRangeDays = 1 | 7 | 30;

export const DAY_RANGE_DAYS: DateRangeDays[] = [1, 7, 30];

const DAY_RANGE_LABELS: Record<DateRangeDays, string> = { 1: "Today", 7: "Last 7 days", 30: "Last 30 days" };

export function presetLabel(days: DateRangeDays): string {
  return DAY_RANGE_LABELS[days];
}

// Days are plain: "2026-09-19".
export const dayOf = (d: Date) => wallTime(d).slice(0, 10);

// addDays counts in UTC, where every day has 24 hours.
export const addDays = (day: string, n: number) => new Date(Date.parse(day) + n * 86_400_000).toISOString().slice(0, 10);

const midnight = (day: string) => momentAt(`${day}T00:00:00`).toISOString();

// boundsOf turns an inclusive range of days into a DayRange.
export const boundsOf = (first: string, last: string): DayRange => ({ start: midnight(first), end: midnight(addDays(last, 1)) });

// dayRange returns the range a preset stands for, in the reader's own days.
export function dayRange(days: DateRangeDays, now: Date = new Date()): DayRange {
  const today = dayOf(now);
  return boundsOf(addDays(today, 1 - days), today);
}

// matchesPreset returns the preset that covers exactly this range, or null.
export function matchesPreset(range: DayRange, now: Date = new Date()): DateRangeDays | null {
  const isIt = (days: DateRangeDays) => {
    const { start, end } = dayRange(days, now);
    return start === range.start && end === range.end;
  };
  return DAY_RANGE_DAYS.find(isIt) ?? null;
}

// startDay returns the first day of a range as a plain day.
export function startDay(range: DayRange): string | undefined {
  if (!range.start) return undefined;
  if (range.start.length <= 10) return range.start; // already a plain day
  const d = new Date(range.start);
  return Number.isNaN(d.getTime()) ? undefined : dayOf(d);
}

// endDay returns the last day inside a range. A timestamp end is exclusive, a bare day is
// inclusive.
export function endDay(range: DayRange): string | undefined {
  if (!range.end) return undefined;
  if (range.end.length <= 10) return range.end; // already a plain, inclusive day
  const d = new Date(range.end);
  return Number.isNaN(d.getTime()) ? undefined : addDays(dayOf(d), -1);
}

// In an address, "7-days" are the last seven whenever that is opened, and "2026-12-01..2026-12-31" are always the same.
const IN_ADDRESS: Record<string, DateRangeDays> = { today: 1, "7-days": 7, "30-days": 30 };

export function rangeText(range: DayRange): string {
  const preset = matchesPreset(range);
  if (preset) return Object.keys(IN_ADDRESS).find((name) => IN_ADDRESS[name] === preset)!;
  const [first, last] = [startDay(range) ?? "", endDay(range) ?? ""];
  return first || last ? `${first}..${last}` : "";
}

export function rangeOf(text: string): DayRange {
  if (IN_ADDRESS[text]) return dayRange(IN_ADDRESS[text]);
  const [start, end] = text.split("..");
  return { ...(start && { start }), ...(end && { end }) };
}

const MONTHS = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];

// monthDay turns "2026-09-19" into "19 Sep".
function monthDay(day: string): string {
  const [, month, date] = day.split("-").map(Number);
  return `${date} ${MONTHS[month - 1]}`;
}

// dayRangeLabel is the text on the filter's button. It has a year unless everything is in this one: "1 Jan – 31 Dec 2025".
export function dayRangeLabel(range: DayRange, now: Date = new Date()): string {
  const preset = matchesPreset(range, now);
  if (preset) return DAY_RANGE_LABELS[preset];
  const first = startDay(range);
  const last = endDay(range);
  const yearOf = (day: string) => day.slice(0, 4);
  const withYear = (day: string, other = day) => (yearOf(day) === yearOf(dayOf(now)) && yearOf(other) === yearOf(day) ? monthDay(day) : `${monthDay(day)} ${yearOf(day)}`);
  if (first && last) {
    if (first === last) return withYear(first);
    return `${yearOf(first) === yearOf(last) ? monthDay(first) : withYear(first, last)} – ${withYear(last, first)}`;
  }
  if (first) return `From ${withYear(first)}`;
  if (last) return `Until ${withYear(last)}`;
  return "Any dates";
}
