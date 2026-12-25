// The number and date controls. DateControl's values have no time zone:
// "YYYY-MM-DDTHH:mm:ss", "YYYY-MM-DD" or "HH:mm".

import { useEffect, useRef, useState, type ReactNode } from "react";
import { Button, Calendar, DateField, DatePicker, Label, NumberField, Popover, RangeCalendar, TimeField } from "@heroui/react";
import { CalendarDate, CalendarDateTime, Time } from "@internationalized/date";
import type { DateValue } from "react-aria-components";
import { CalendarIcon } from "./icons";

const pad2 = (n: number) => String(n).padStart(2, "0");

// The year has four digits even while it is being typed: 2, 20, 202, 2026.
const dayText = (d: { year: number; month: number; day: number }) => `${String(d.year).padStart(4, "0")}-${pad2(d.month)}-${pad2(d.day)}`;

function parseLocalDate(s: string): CalendarDate | null {
  const m = s.match(/^(\d{4})-(\d{1,2})-(\d{1,2})/);
  return m && new CalendarDate(Number(m[1]), Number(m[2]), Number(m[3]));
}

function parseLocalDateTime(s: string): CalendarDateTime | null {
  const d = parseLocalDate(s);
  if (!d) return null;
  const t = parseLocalTime(s.slice(s.indexOf("T") + 1));
  return new CalendarDateTime(d.year, d.month, d.day, t?.hour ?? 0, t?.minute ?? 0);
}

function parseLocalTime(s: string): Time | null {
  const m = s.match(/^(\d{1,2}):(\d{1,2})/);
  if (!m) return null;
  return new Time(Number(m[1]), Number(m[2]));
}

// onChange gets null when the input is cleared. name labels a control without a label.
export function NumberControl({
  value,
  onChange,
  min,
  max,
  step,
  label,
  name,
  help,
}: {
  value: any;
  onChange: (n: number | null) => void;
  min?: number;
  max?: number;
  step?: number;
  label?: ReactNode;
  name?: string;
  help?: ReactNode;
}) {
  const num = value == null || value === "" ? NaN : Number(value);
  // While somebody types, the input goes on with the number from before: with a new one it would
  // tidy up what is not finished, and "12." would lose its point.
  const [typed, setTyped] = useState<{ number: number; before: number }>();
  const before = typed && Object.is(typed.number, num) ? typed.before : num;
  const whole = Number.isInteger(step) && (Number.isNaN(before) || Number.isInteger(before));
  const pass = (n: number) => onChange(Number.isFinite(n) ? n : null);
  const type = (text: string, number: number) => {
    const next = text === "" || !Number.isNaN(number) ? number : before; // "-" is none yet
    if (Object.is(next, num)) return;
    setTyped({ number: next, before });
    pass(next);
  };
  return (
    <NumberField.Root
      className="w-full"
      minValue={min}
      maxValue={max}
      step={step}
      formatOptions={{ maximumFractionDigits: whole ? 0 : 15 }}
      commitBehavior="validate" // clamping would show another number than is stored
      validationBehavior="aria" // the server says what is wrong, where the browser would only block the form
      isInvalid={before < (min ?? -Infinity) || before > (max ?? Infinity)}
      aria-label={name}
      value={before}
      onChange={(n) => {
        setTyped(undefined);
        pass(n);
      }}
    >
      {({ state }) => (
        <>
          {label}
          <NumberField.Group>
            <NumberField.DecrementButton />
            <TypedNumber text={state.inputValue} number={state.numberValue} onType={type} />
            <NumberField.IncrementButton />
          </NumberField.Group>
          {help}
        </>
      )}
    </NumberField.Root>
  );
}

// TypedNumber tells about every key. The field itself passes on a number when it loses the focus.
function TypedNumber({ text, number, onType }: { text: string; number: number; onType: (text: string, number: number) => void }) {
  const isTyping = useRef(false);
  useEffect(() => {
    if (isTyping.current) onType(text, number);
    isTyping.current = false;
  }, [text]);
  return <NumberField.Input onInput={() => (isTyping.current = true)} />;
}

export function DateControl({
  mode,
  value,
  onChange,
  label,
  name,
  help,
}: {
  mode: "date" | "time" | "datetime";
  value: string;
  onChange: (v: string) => void;
  label?: ReactNode;
  name?: string;
  help?: ReactNode;
}) {
  if (mode === "time") {
    return (
      <TimeField.Root className="w-full" aria-label={name} value={parseLocalTime(value)} onChange={(t) => onChange(t ? `${pad2(t.hour)}:${pad2(t.minute)}` : "")}>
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
      <DatePicker.Root className="w-full" aria-label={name} granularity="day" value={parseLocalDate(value)} onChange={(d) => onChange(d ? dayText(d) : "")}>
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
      aria-label={name}
      granularity="minute"
      value={parseLocalDateTime(value)}
      onChange={(dt) => onChange(dt ? `${dayText(dt)}T${pad2(dt.hour)}:${pad2(dt.minute)}:${pad2(dt.second)}` : "")}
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

export type { DayRange };

// Not through a Date, which would read the day as UTC.
function parseDay(day?: string): CalendarDate | null {
  if (!day) return null;
  const m = /^(\d{4})-(\d{2})-(\d{2})/.exec(day);
  if (!m) return null;
  return new CalendarDate(Number(m[1]), Number(m[2]), Number(m[3]));
}

// DateRangeControl is the date filter: a button that opens presets and a calendar.
export function DateRangeControl({
  value,
  onChange,
}: {
  value: DayRange;
  onChange: (range: DayRange) => void;
}) {
  const selection = matchesPreset(value) ?? (value.start || value.end ? "custom" : null);
  // The calendar's last day is inclusive, the range's end is not.
  const start = parseDay(startDay(value));
  const end = parseDay(endDay(value));
  const [open, setOpen] = useState(false);
  const apply = (range: DayRange) => {
    onChange(range);
    setOpen(false);
  };
  return (
    <Popover isOpen={open} onOpenChange={setOpen}>
      <Button size="sm" variant="outline">
        <CalendarIcon className="size-4" />
        {dayRangeLabel(value)}
      </Button>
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
            onPress={() => apply({})}
          >
            Any dates
          </Button>
        </div>
        <div className="pt-3">
          <RangeCalendar.Root
            value={start && end ? { start, end } : null}
            onChange={(range) => {
              if (!range) return;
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
