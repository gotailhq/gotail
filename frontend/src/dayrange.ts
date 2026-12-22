// Date ranges for the admin's date filter. The bounds are timestamps at local midnight,
// because the API reads a bare day in UTC.

// DayRange runs from local midnight of the first day to local midnight after the last one.
// The last day to show is endDay(range), never end. A missing side is unbounded.
export type DayRange = { start?: string; end?: string };

// DateRangeDays is how many days a preset covers, counting today.
export type DateRangeDays = 1 | 7 | 30;

export const DAY_RANGE_DAYS: DateRangeDays[] = [1, 7, 30];

const DAY_RANGE_LABELS: Record<DateRangeDays, string> = { 1: "Today", 7: "Last 7 days", 30: "Last 30 days" };

export function presetLabel(days: DateRangeDays): string {
  return DAY_RANGE_LABELS[days];
}

// localBounds turns an inclusive range of local days into a DayRange.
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

// matchesPreset returns the preset that covers exactly this range, or null.
export function matchesPreset(range: DayRange, now: Date = new Date()): DateRangeDays | null {
  if (!range.start || !range.end) return null;
  for (const days of DAY_RANGE_DAYS) {
    const preset = dayRange(days, now);
    if (preset.start === range.start && preset.end === range.end) return days;
  }
  return null;
}

function pad2(n: number): string {
  return String(n).padStart(2, "0");
}

// Local getters, because toISOString would give the UTC day.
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

// endDay returns the last day inside a range. A timestamp end is exclusive, a bare day is
// inclusive.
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

// dayRangeLabel is the text on the filter's button.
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
