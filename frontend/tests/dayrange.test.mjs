// Regression test for the date filter's timezone handling, with time pinned.
//
// The bug this covers: "Today" was computed from a UTC date string, so a reader
// at UTC+3 clicking it just after local midnight saw yesterday's entries, and the
// first hours of their own day belonged to no day at all. Ranges are now
// local-day boundaries sent as timestamps.
//
// A fake clock is installed before the module is imported, so the presets (which
// read the current time internally) are computed for a fixed moment: 19 Sep 2026,
// 12:07 local. That moment is chosen because it is just after local midnight in a
// positive-offset zone, which is exactly where the old code went wrong.
//
// Run it in several zones to exercise the maths:
//
//   $env:TZ = "Europe/Kiev"; node tests/dayrange.test.mjs

const FIXED_NOW = new Date(2026, 8, 19, 0, 7, 0).getTime();
const RealDate = Date;
class FakeDate extends RealDate {
  constructor(...args) {
    if (args.length === 0) super(FIXED_NOW);
    else super(...args);
  }
  static now() {
    return FIXED_NOW;
  }
}
globalThis.Date = FakeDate;

const { dayRange, matchesPreset, dayRangeLabel, endDay, startDay, localBounds } = await import("../src/dayrange.ts");

let failures = 0;
const check = (name, ok, detail = "") => {
  console.log(`${ok ? "PASS" : "FAIL"}  ${name}${ok || !detail ? "" : ` — ${detail}`}`);
  if (!ok) failures++;
};

const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
const offsetMin = -new RealDate(FIXED_NOW).getTimezoneOffset();
console.log(`timezone: ${tz} (UTC${offsetMin >= 0 ? "+" : ""}${(offsetMin / 60).toFixed(2)}), now: ${new Date().toString()}`);

const now = new Date(); // the fixed moment
const today = dayRange(1);
const start = new Date(today.start);
const end = new Date(today.end);

check(
  "Today starts at local midnight of the same day",
  start.getHours() === 0 && start.getMinutes() === 0 && start.getDate() === 19 && start.getMonth() === 8,
  `${today.start} -> ${start.toString()}`
);
check(
  "Today ends at the next local midnight",
  end.getHours() === 0 && end.getMinutes() === 0 && end.getDate() === 20,
  `${today.end} -> ${end.toString()}`
);
check(
  "the moment that exposed the bug falls inside Today",
  start <= now && now < end,
  `now ${now.toString()} in ${start.toString()} .. ${end.toString()}`
);
check(
  "Today covers exactly one day",
  end.getTime() - start.getTime() === 24 * 60 * 60 * 1000,
  `${(end.getTime() - start.getTime()) / 3600000} hours`
);

const week = dayRange(7);
check(
  "Last 7 days starts six local days back, at local midnight",
  new Date(week.start).getDate() === 13 && new Date(week.start).getHours() === 0,
  `${week.start} -> ${new Date(week.start).toString()}`
);
check("Last 7 days ends with today", week.end === today.end, `${week.end} vs ${today.end}`);

const month = dayRange(30);
check(
  "Last 30 days spans 30 local days",
  Math.round((new Date(month.end).getTime() - new Date(month.start).getTime()) / 86400000) === 30,
  `${month.start} .. ${month.end}`
);

// Across a month boundary, so the day arithmetic cannot be a simple offset.
const acrossMonths = localBounds(new Date(2026, 7, 30), new Date(2026, 8, 1));
check(
  "a range crossing a month boundary keeps its local days",
  new Date(acrossMonths.start).getDate() === 30 &&
    new Date(acrossMonths.start).getMonth() === 7 &&
    new Date(acrossMonths.end).getDate() === 2 &&
    new Date(acrossMonths.end).getMonth() === 8,
  `${acrossMonths.start} .. ${acrossMonths.end}`
);

// What a hand-picked calendar range produces.
const custom = localBounds(new Date(2026, 8, 1), new Date(2026, 8, 3));
check(
  "a calendar range uses local boundaries",
  new Date(custom.start).getDate() === 1 &&
    new Date(custom.start).getHours() === 0 &&
    new Date(custom.end).getDate() === 4 &&
    new Date(custom.end).getHours() === 0,
  `${custom.start} .. ${custom.end}`
);

// The days inside a range. This is the second bug: the calendar and the button
// were handed the exclusive upper bound and so showed one day too many ("Today"
// reading as the 19th–20th).
check(
  "Today contains exactly one day",
  startDay(today) === "2026-09-19" && endDay(today) === "2026-09-19",
  `startDay=${startDay(today)} endDay=${endDay(today)}`
);
check(
  "Last 7 days contains seven days",
  startDay(week) === "2026-09-13" && endDay(week) === "2026-09-19",
  `startDay=${startDay(week)} endDay=${endDay(week)}`
);
check(
  "Last 30 days ends on today, not tomorrow",
  endDay(month) === "2026-09-19",
  `endDay=${endDay(month)}`
);
check(
  "a two-day range reads as two days",
  startDay(localBounds(new Date(2026, 8, 1), new Date(2026, 8, 2))) === "2026-09-01" &&
    endDay(localBounds(new Date(2026, 8, 1), new Date(2026, 8, 2))) === "2026-09-02",
  `${startDay(localBounds(new Date(2026, 8, 1), new Date(2026, 8, 2)))} .. ${endDay(localBounds(new Date(2026, 8, 1), new Date(2026, 8, 2)))}`
);
check("a single-day range is not labelled as a span", dayRangeLabel({ start: today.start, end: today.end }) === "Today", dayRangeLabel({ start: today.start, end: today.end }));

// The labels the button shows.
check("the button says Today for today", dayRangeLabel(today) === "Today", dayRangeLabel(today));
check("the button says Last 7 days for a week", dayRangeLabel(week) === "Last 7 days", dayRangeLabel(week));
check("the button says Last 30 days for a month", dayRangeLabel(month) === "Last 30 days", dayRangeLabel(month));
check("an empty range reads as Any dates", dayRangeLabel({}) === "Any dates", dayRangeLabel({}));
check("a hand-picked range is not mistaken for a preset", matchesPreset(custom) === null, String(matchesPreset(custom)));
check(
  "a range from an older bookmark (bare days) still reads sensibly",
  dayRangeLabel({ start: "2026-09-01", end: "2026-09-03" }) === "1 Sep – 3 Sep",
  dayRangeLabel({ start: "2026-09-01", end: "2026-09-03" })
);

// In a zone ahead of UTC the old implementation, which sliced the UTC date,
// resolved "Today" to the previous local day — the bug the user hit.
const utcDayOfLocalMidnight = new RealDate(today.start).toISOString().slice(0, 10);
const localDayOfMidnight = `${new Date(today.start).getFullYear()}-${String(new Date(today.start).getMonth() + 1).padStart(2, "0")}-${String(new Date(today.start).getDate()).padStart(2, "0")}`;
if (offsetMin > 0) {
  check(
    "in a positive-offset zone the old UTC date would have been yesterday (sanity check)",
    utcDayOfLocalMidnight === "2026-09-18" && localDayOfMidnight === "2026-09-19",
    `utc ${utcDayOfLocalMidnight}, local ${localDayOfMidnight}`
  );
} else {
  console.log(`(zone at UTC${offsetMin}/${60}: the UTC-day sanity check does not apply, boundaries verified above)`);
}

console.log("");
console.log(failures === 0 ? "ALL CHECKS PASSED" : `${failures} CHECK(S) FAILED`);
process.exit(failures === 0 ? 0 : 1);
