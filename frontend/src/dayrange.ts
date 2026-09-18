// Date-range maths for the admin's date filter, kept in its own module so it can
// be tested in a non-UTC timezone without a browser.
//
// The values are timestamps, not bare days, on purpose. A bare day is read by the
// API as a whole UTC day, so a reader in Kyiv (UTC+3) clicking "Today" at 00:07
// local would be shown yesterday — and the first hours of their today would fall
// outside both days. Local boundaries keep the filter agreeing with the reader's
// own clock.

// DayRange is an inclusive range of days; either end may be missing, which means
// "no bound on that side".
//
//   - `start` is the first day, at local midnight.
//   - `end` is the day *after* the last one, at local midnight: the API treats the
//     upper bound as exclusive, which is what makes "from X to Y" mean all of Y.
//
// So the last day a reader sees is always `endDay(range)`, never `end` itself.
export type DayRange = { start?: string; end?: string };

// DateRangeDays is how many days a preset covers, counting today.
export type DateRangeDays = 1 | 7 | 30;

// DAY_RANGE_DAYS are the presets the widget offers, in order.
export const DAY_RANGE_DAYS: DateRangeDays[] = [1, 7, 30];

const DAY_RANGE_LABELS: Record<DateRangeDays, string> = { 1: "Today", 7: "Last 7 days", 30: "Last 30 days" };

// dayRangeLabel is the name of a preset.
export function presetLabel(days: DateRangeDays): string {
  return DAY_RANGE_LABELS[days];
}

// localBounds turns an inclusive range of local days into the query bounds the
// API wants: local midnight of the first day, up to local midnight of the day
// after the last (the API treats the end as exclusive).
export function localBounds(firstDay: Date, lastDay: Date): DayRange {
  const from = new Date(firstDay);
  from.setHours(0, 0, 0, 0);
  const afterLast = new Date(lastDay);
  afterLast.setHours(0, 0, 0, 0);
  afterLast.setDate(afterLast.getDate() + 1);
  return { start: from.toISOString(), end: afterLast.toISOString() };
}

// dayRange returns the range a preset stands for, in the reader's own days.
export function dayRange(days: DateRangeDays, now: Date = new Date()): DayRange {
  const first = new Date(now);
  first.setDate(first.getDate() - (days - 1));
  return localBounds(first, now);
}

// matchesPreset reports which preset a range is, so the widget can show it as
// selected (and fall back to the dates themselves otherwise).
export function matchesPreset(range: DayRange, now: Date = new Date()): DateRangeDays | null {
  if (!range.start || !range.end) return null;
  for (const days of DAY_RANGE_DAYS) {
    const preset = dayRange(days, now);
    if (preset.start === range.start && preset.end === range.end) return days;
  }
  return null;
}

// pad2 zero-pads a month or day number for a "YYYY-MM-DD" string.
function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

// localDayOf renders a Date as the day it is where the reader is: local getters,
// never toISOString, which would answer in UTC and shift the day for anyone east
// or west of it.
function localDayOf(d: Date): string {
  return `${d.getFullYear()}-${pad2(d.getMonth() + 1)}-${pad2(d.getDate())}`;
}

// startDay returns the first day of a range as a plain day.
export function startDay(range: DayRange): string | undefined {
  if (!range.start) return undefined;
  if (range.start.length <= 10) return range.start; // already a plain day
  const d = new Date(range.start);
  return Number.isNaN(d.getTime()) ? undefined : localDayOf(d);
}

// endDay returns the last day *inside* a range as a plain day.
//
// The two forms a range can be in differ by one day at the end: a timestamp
// `end` is the exclusive bound the API wants (local midnight after the last day),
// while a bare day — what a link written before the bounds were timestamps may
// still carry — is inclusive. Feeding the exclusive bound to the calendar, whose
// own end is inclusive, is what made "Today" highlight today *and* tomorrow.
export function endDay(range: DayRange): string | undefined {
  if (!range.end) return undefined;
  if (range.end.length <= 10) return range.end; // already a plain, inclusive day
  const d = new Date(range.end);
  if (Number.isNaN(d.getTime())) return undefined;
  d.setDate(d.getDate() - 1);
  return localDayOf(d);
}

// monthDay renders "19 Sep" for a day or a timestamp, in local time.
export function monthDay(value?: string): string {
  if (!value) return "";
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(value);
  const d = value.length > 10 ? new Date(value) : m ? new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3])) : new Date(value);
  if (Number.isNaN(d.getTime())) return value;
  const names = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"];
  return `${d.getDate()} ${names[d.getMonth()]}`;
}

// dayRangeLabel is what the widget's button shows: the preset's name when one is
// active, otherwise the days themselves, otherwise "Any dates".
export function dayRangeLabel(range: DayRange, now: Date = new Date()): string {
  const preset = matchesPreset(range, now);
  if (preset) return DAY_RANGE_LABELS[preset];
  const first = startDay(range);
  const last = endDay(range);
  const singleDay = first && last && first === last;
  if (first && last) return singleDay ? monthDay(first) : `${monthDay(first)} – ${monthDay(last)}`;
  if (first) return `From ${monthDay(first)}`;
  if (last) return `Until ${monthDay(last)}`;
  return "Any dates";
}
