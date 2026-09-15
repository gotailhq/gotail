// Shared HeroUI v3 number and date controls, used by both the model-field
// renderer (fields.tsx) and the block editors (blocks/primitives.tsx).
//
// Values round-trip as naive local-time strings: "YYYY-MM-DDTHH:mm:ss"
// (datetime), "YYYY-MM-DD" (date) or "HH:mm" (time). HeroUI date controls
// work on @internationalized/date values, so these helpers bridge the two.

import { type ReactNode } from "react";
import { Calendar, DatePicker, DateField, Label, NumberField, TimeField } from "@heroui/react";
import { CalendarDate, CalendarDateTime, Time } from "@internationalized/date";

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
