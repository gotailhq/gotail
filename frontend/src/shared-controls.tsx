// Shared HeroUI v3 number and date controls, used by both the model-field
// renderer (fields.tsx) and the block editors (blocks/primitives.tsx).
//
// Values round-trip as naive local-time strings: "YYYY-MM-DDTHH:mm:ss"
// (datetime), "YYYY-MM-DD" (date) or "HH:mm" (time). HeroUI date controls
// work on @internationalized/date values, so these helpers bridge the two.

import { useState, type ReactNode } from "react";
import { Button, Calendar, DateField, DatePicker, Label, NumberField, Popover, RangeCalendar, TimeField } from "@heroui/react";
import { CalendarDate, CalendarDateTime, Time } from "@internationalized/date";
import type { DateValue } from "react-aria-components";
import { CalendarIcon } from "./icons";

const pad2 = (n: number) => String(n).padStart(2, "0");

function parseLocalDate(s: string): CalendarDate | null {
  if (!s) return null;
  const m = s.match(/^(\d{4})-(\d{1,2})-(\d{1,2})/);
  if (!m) return null;
  return new CalendarDate(Number(m[1]), Number(m[2]), Number(m[3]));
}

function parseLocalDateTime(s: string): CalendarDateTime | null {
  const d = parseLocalDate(s);
  if (!d) return null;
  // "YYYY-MM-DDTHH:mm[:ss]" without a zone parses as local time.
  const dt = new Date(s);
  if (isNaN(dt.getTime())) return null;
  return new CalendarDateTime(d.year, d.month, d.day, dt.getHours(), dt.getMinutes());
}

function parseLocalTime(s: string): Time | null {
  if (!s) return null;
  const m = s.match(/^(\d{1,2}):(\d{1,2})/);
  if (!m) return null;
  return new Time(Number(m[1]), Number(m[2]));
}

// ---------------------------------------------------------------------------
// Number: HeroUI NumberField with steppers and declared min/max/step.
// `value` is whatever the parent holds (number, string or null); `onChange`
// receives a finite number or null when the input is cleared.
// ---------------------------------------------------------------------------
export function NumberControl({
  value,
  onChange,
  min,
  max,
  step,
  label,
  help,
}: {
  value: any;
  onChange: (n: number | null) => void;
  min?: number;
  max?: number;
  step?: number;
  label?: ReactNode;
  help?: ReactNode;
}) {
  const num = value == null || !Number.isFinite(Number(value)) ? undefined : Number(value);
  // A declared step wins; otherwise default step 1 would revert decimal
  // typing, so values that already carry a fraction snap to hundredths.
  const effectiveStep = step ?? (String(value ?? "").includes(".") ? 0.01 : 1);
  return (
    <NumberField.Root
      className="w-full"
      minValue={min}
      maxValue={max}
      step={effectiveStep}
      value={num}
      onChange={(n) => onChange(Number.isFinite(n) ? n : null)}
    >
      {label}
      <NumberField.Group>
        <NumberField.DecrementButton />
        <NumberField.Input />
        <NumberField.IncrementButton />
      </NumberField.Group>
      {help}
    </NumberField.Root>
  );
}

// ---------------------------------------------------------------------------
// Date/time/datetime: HeroUI DatePicker/TimeField. RAC's Calendar renders no
// grid of its own, so the calendar is composed explicitly (Header + Grid +
// year picker), per HeroUI docs. Datetime serializes with seconds so the
// stored value is always valid RFC 3339.
// ---------------------------------------------------------------------------
export function DateControl({
  mode,
  value,
  onChange,
  label,
  help,
}: {
  mode: "date" | "time" | "datetime";
  value: string;
  onChange: (v: string) => void;
  label?: ReactNode;
  help?: ReactNode;
}) {
  if (mode === "time") {
    return (
      <TimeField.Root className="w-full" value={parseLocalTime(value)} onChange={(t) => onChange(t ? `${pad2(t.hour)}:${pad2(t.minute)}` : "")}>
        {label}
        <TimeField.Group>
          <TimeField.Input>
            {(segment) => <TimeField.Segment segment={segment} />}
          </TimeField.Input>
        </TimeField.Group>
        {help}
      </TimeField.Root>
    );
  }
  const calendar = (
    <Calendar.Root>
      <Calendar.Header>
        <Calendar.YearPickerTrigger>
          <Calendar.YearPickerTriggerHeading />
          <Calendar.YearPickerTriggerIndicator />
        </Calendar.YearPickerTrigger>
        <Calendar.NavButton slot="previous" />
        <Calendar.NavButton slot="next" />
      </Calendar.Header>
      <Calendar.Grid>
        <Calendar.GridHeader>{(day) => <Calendar.HeaderCell>{day}</Calendar.HeaderCell>}</Calendar.GridHeader>
        <Calendar.GridBody>{(date) => <Calendar.Cell date={date} />}</Calendar.GridBody>
      </Calendar.Grid>
      <Calendar.YearPickerGrid>
        <Calendar.YearPickerGridBody>{({ year }) => <Calendar.YearPickerCell year={year} />}</Calendar.YearPickerGridBody>
      </Calendar.YearPickerGrid>
    </Calendar.Root>
  );
  if (mode === "date") {
    return (
      <DatePicker.Root className="w-full" granularity="day" value={parseLocalDate(value)} onChange={(d) => onChange(d ? `${d.year}-${pad2(d.month)}-${pad2(d.day)}` : "")}>
        {() => (
          <>
            {label}
            <DateField.Group fullWidth>
              <DateField.Input>
                {(segment) => <DateField.Segment segment={segment} />}
              </DateField.Input>
              <DateField.Suffix>
                <DatePicker.Trigger>
                  <DatePicker.TriggerIndicator />
                </DatePicker.Trigger>
              </DateField.Suffix>
            </DateField.Group>
            <DatePicker.Popover className="flex flex-col gap-3">{calendar}</DatePicker.Popover>
            {help}
          </>
        )}
      </DatePicker.Root>
    );
  }
  return (
    <DatePicker.Root
      className="w-full"
      granularity="minute"
      value={parseLocalDateTime(value)}
      onChange={(dt) => onChange(dt ? `${dt.year}-${pad2(dt.month)}-${pad2(dt.day)}T${pad2(dt.hour)}:${pad2(dt.minute)}:${pad2(dt.second)}` : "")}
    >
      {({ state }) => (
        <>
          {label}
          <DateField.Group fullWidth>
            <DateField.Input>
              {(segment) => <DateField.Segment segment={segment} />}
            </DateField.Input>
            <DateField.Suffix>
              <DatePicker.Trigger>
                <DatePicker.TriggerIndicator />
              </DatePicker.Trigger>
            </DateField.Suffix>
          </DateField.Group>
          <DatePicker.Popover className="flex flex-col gap-3">
            {calendar}
            <div className="flex items-center justify-between">
              <Label>Time</Label>
              <TimeField aria-label="Time" granularity="minute" value={state.timeValue ?? undefined} onChange={(v) => v && state.setTimeValue(v)}>
                <TimeField.Group variant="secondary">
                  <TimeField.Input>{(segment) => <TimeField.Segment segment={segment} />}</TimeField.Input>
                </TimeField.Group>
              </TimeField>
            </div>
          </DatePicker.Popover>
          {help}
        </>
      )}
    </DatePicker.Root>
  );
}

// DayRange and the date maths live in ./dayrange, so they can be tested in a
// non-UTC timezone without a browser.
import {
  DAY_RANGE_DAYS,
  dayRange,
  dayRangeLabel,
  endDay,
  localBounds,
  matchesPreset,
  presetLabel,
  startDay,
  type DayRange,
} from "./dayrange";

// Re-exported so a screen imports the type from the control it uses.
export type { DayRange };

// parseDay turns a plain day into a CalendarDate. Reading the numbers straight
// out of the string (rather than going through a Date) keeps the day exactly as
// written, whatever the timezone of the browser.
function parseDay(day?: string): CalendarDate | null {
  if (!day) return null;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(day);
  if (!m) return null;
  return new CalendarDate(Number(m[1]), Number(m[2]), Number(m[3]));
}

// DateRangeControl is the date filter: a single button that opens the widget.
// Inside are the presets (Today, Last 7 days, Last 30 days) and the calendar for
// anything else, so the filter line stays one control wide and the common cases
// are one click away.
//
// HeroUI's Popover is react-aria's DialogTrigger, which needs a trigger of its
// own — passing isOpen alone does nothing.
export function DateRangeControl({
  value,
  onChange,
  onClear,
}: {
  value: DayRange;
  onChange: (range: DayRange) => void;
  // Clears the date filter (the button in the widget says "Any dates").
  onClear: () => void;
}) {
  const selection = matchesPreset(value) ?? (value.start || value.end ? "custom" : null);
  // The calendar speaks in inclusive days, while the range stores an exclusive
  // upper bound: hand it the last day the reader should see, or it highlights one
  // day too many.
  const start = parseDay(startDay(value));
  const end = parseDay(endDay(value));
  // Picking dates is the end of the interaction, so the widget closes itself;
  // clicking through presets one by one is still possible because only the
  // chosen one applies a change.
  const [open, setOpen] = useState(false);
  const apply = (range: DayRange) => {
    onChange(range);
    setOpen(false);
  };
  return (
    <Popover isOpen={open} onOpenChange={setOpen}>
      <Popover.Trigger>
        <Button size="sm" variant="outline">
          <CalendarIcon className="size-4" />
          {dayRangeLabel(value)}
        </Button>
      </Popover.Trigger>
      <Popover.Content className="p-4">
        <div className="flex flex-wrap items-center gap-2 border-b border-border pb-3">
          {DAY_RANGE_DAYS.map((days) => (
            <Button
              key={days}
              size="sm"
              variant={selection === days ? "primary" : "outline"}
              onPress={() => apply(dayRange(days))}
            >
              {presetLabel(days)}
            </Button>
          ))}
          <Button
            size="sm"
            variant={selection === null ? "primary" : "ghost"}
            onPress={() => {
              onClear();
              setOpen(false);
            }}
          >
            Any dates
          </Button>
        </div>
        <div className="pt-3">
          <RangeCalendar.Root
            value={start && end ? { start, end } : null}
            onChange={(range) => {
              if (!range) return;
              // The same local bounds the presets use: the days the calendar
              // shows are the reader's days.
              const first = new Date(range.start.year, range.start.month - 1, range.start.day);
              const last = new Date(range.end.year, range.end.month - 1, range.end.day);
              apply(localBounds(first, last));
            }}
          >
            <RangeCalendar.Header>
              <RangeCalendar.NavButton slot="previous" />
              <RangeCalendar.Heading />
              <RangeCalendar.NavButton slot="next" />
            </RangeCalendar.Header>
            <RangeCalendar.Grid>
              <RangeCalendar.GridHeader>{(day) => <RangeCalendar.HeaderCell>{day}</RangeCalendar.HeaderCell>}</RangeCalendar.GridHeader>
              <RangeCalendar.GridBody>{(date) => <RangeCalendar.Cell date={date} />}</RangeCalendar.GridBody>
            </RangeCalendar.Grid>
          </RangeCalendar.Root>
        </div>
      </Popover.Content>
    </Popover>
  );
}
