// The controls for numbers, dates and time zones. DateControl's values have no zone:
// "YYYY-MM-DDTHH:mm:ss", "YYYY-MM-DD" or "HH:mm".

import { useEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { Autocomplete, Button, Calendar, DateField, DatePicker, Description, Input, Label, ListBox, ListLayout, NumberField, Popover, RangeCalendar, SearchField, TextField, TimeField, Virtualizer } from "@heroui/react";
import { CalendarDate, type CalendarIdentifier, CalendarDateTime, createCalendar, DateFormatter, getLocalTimeZone, GregorianCalendar, Time, toCalendar, today } from "@internationalized/date";
import { useLocale } from "react-aria";
import { boundsOf, DAY_RANGE_DAYS, dayRange, dayRangeLabel, endDay, matchesPreset, presetLabel, startDay, type DayRange } from "./dayrange";
import { exactNumber, formatTime, slugify } from "./format";
import { useClock, useLatest } from "./hooks";
import { CalendarIcon } from "./icons";
import { MutedText } from "./ui";
import { known, zone } from "./zone";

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

// inZone lets a calendar mark the day that is today in the zone of the admin. By itself it takes that of the browser.
const inZone = (calendar: ReactNode) => ({ state }: { state: { timeZone: string } }) => {
  state.timeZone = zone() ?? state.timeZone;
  return calendar;
};

// onChange gets null when the input is cleared, a bigint for a whole number that JavaScript would round, and a text for what
// is no number. name labels a control without a label.
export function NumberControl({
  value,
  onChange,
  min,
  max,
  step,
  label,
  name,
  help,
  isInvalid,
}: {
  value: any;
  onChange: (n: number | bigint | string | null) => void;
  min?: number;
  max?: number;
  step?: number;
  label?: ReactNode;
  name?: string;
  help?: ReactNode;
  isInvalid?: boolean;
}) {
  const num = value == null || value === "" ? NaN : exactNumber(String(value));
  // While somebody types, the input goes on with the number from before: with a new one it would
  // tidy up what is not finished, and "12." would lose its point.
  const [typed, setTyped] = useState<{ number: number | bigint; read: number; before: number; hasOwnSigns: boolean }>();
  const isPlain = useRef(false);
  if (typeof num === "bigint" && !typed) isPlain.current = true; // for good: another box would take the keyboard away
  if (isPlain.current) {
    return (
      <TextField className="w-full" aria-label={name} isInvalid={isInvalid} validationBehavior="aria" value={String(value ?? "")} onChange={(text) => onChange(written(text))}>
        {label}
        <Input inputMode="numeric" autoComplete="off" />
        {help}
      </TextField>
    );
  }
  const before = typed && Object.is(typed.number, num) ? typed.before : Number(num);
  const whole = Number.isInteger(step) && (Number.isNaN(before) || Number.isInteger(before));
  const pass = (n: number | bigint) => onChange(typeof n === "bigint" || Number.isFinite(n) ? n : null);
  const isLarge = typeof typed?.number === "bigint"; // the field itself sees it rounded
  const type = (text: string, read: number, previous: string) => {
    const { group = "" } = signs();
    const exact = exactNumber(inOne(text));
    // The field itself has written the first comma of "1,234". One that comes when there is none is from whoever types.
    const hasOwnSigns = typed?.hasOwnSigns || !group || !previous.includes(group);
    const number = (!whole && hasOwnSigns && withDecimals(text)) || read;
    // "-" is none yet, and "-0" is a plain 0: a form that has it as a text knows no other.
    const next = typeof exact === "bigint" ? exact : text === "" || !Number.isNaN(number) ? number + 0 : before;
    setTyped({ number: next, read, before, hasOwnSigns });
    if (!Object.is(next, num)) pass(next);
  };
  return (
    <NumberField.Root
      className="w-full"
      minValue={min}
      maxValue={max}
      step={step}
      isWheelDisabled // who scrolls on after typing would change the number
      formatOptions={{ maximumFractionDigits: whole ? 0 : 15 }}
      commitBehavior="validate" // clamping would show another number than is stored
      validationBehavior="aria" // the server says what is wrong, where the browser would only block the form
      isInvalid={isInvalid || before < (min ?? -Infinity) || before > (max ?? Infinity)}
      aria-label={name}
      value={before}
      onChange={(n) => {
        if (isLarge) return;
        setTyped(undefined);
        pass(typed && Object.is(n, typed.read) ? typed.number : n);
      }}
    >
      {({ state }) => (
        <>
          {label}
          {/* At Enter, and when a number is pasted, the field would write its own. The browser does what is needed without it. */}
          <NumberField.Group
            onBlur={() => setTyped(undefined)}
            onKeyDownCapture={(e) => ((isLarge && e.key === "Enter") || e.key === "Home" || e.key === "End") && e.stopPropagation()} // Home would set the smallest value
            onPasteCapture={(e) => {
              const text = e.clipboardData.getData("text");
              const isLarge = typeof exactNumber(inOne(text)) === "bigint";
              const number = isLarge ? undefined : numberIn(text, whole);
              if (isLarge || number) e.stopPropagation();
              if (!number) return;
              e.preventDefault();
              document.execCommand("insertText", false, number);
            }}
          >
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

// written is the number that somebody has written in a plain box, or the text while it is none, such as "-".
function written(text: string) {
  const [n, large] = [exactNumber(text), exactNumber(inOne(text))];
  if (typeof large === "bigint") return large;
  return text === "" ? null : String(n) === text ? n : text;
}

const signs = (options?: Intl.NumberFormatOptions) => Object.fromEntries(new Intl.NumberFormat(undefined, options).formatToParts(12345.6).map(({ type, value }) => [type, value]));

// inOne takes out what stands between the thousands: the sign of this browser, or a space or an apostrophe from elsewhere.
const inOne = (text: string) => text.replace(/[\s'’]/g, "").replaceAll(signs().group ?? "", "");

// withDecimals reads "1,5" in an English browser and "1.5" in a German one, where the field sees 15: that sign stands
// between the thousands there. It is what somebody means who is used to the other one. "1,500" stays as it is.
function withDecimals(text: string): number | undefined {
  const { group = "", decimal } = signs();
  const [, sign, before, decimals] = /^(-?)(?=0[.,]|\d+[.,](?:\d\d?|\d{4,})$)(\d+)[.,](\d+)$/.exec(text) ?? []; // no thousands begin with 0
  if (!before || text.includes(decimal) || !text.includes(group)) return undefined;
  return Number(`${sign}${before}.${decimals}`);
}

// numberIn finds the number in what is pasted, such as "12,50 €" or "$1,250.00", and writes it as this browser does. The last sign is the
// one before the decimals, whatever country it is from. Only "1.500" can be both: it is 1500, unless this browser writes 1.5 with a point.
export function numberIn(text: string, isWhole: boolean): string | undefined {
  const { decimal } = signs({ numberingSystem: "latn" });
  const joined = text.trim().replace(/(?<=\d)[ \u00a0\u202f'’](?=\d{3}(?!\d))/g, ""); // but for "10 20", which are two
  const [, minus, digits] = /^([-−]?)(?:[^\d.,()\-−]+\.?)?\s*(\d[\d.,]*)[^\d()\-−]*$/.exec(joined) ?? [];
  if (!digits) return undefined;
  const [, before, sign, after] = /^(.*)([.,])(\d*)$/.exec(digits) ?? ["", digits, "", ""];
  const isOften = before.includes(sign);
  const isGroup = !!sign && after.length === 3 && (isOften || (/^[1-9]\d*$/.test(before) && (isWhole || sign !== decimal)));
  if (sign && isOften && !isGroup) return undefined;
  const isRound = !isGroup && isWhole && /^0+$/.test(after);
  return (minus && "-") + before.replace(/[.,]/g, "") + (isRound ? "" : (after && !isGroup ? decimal : "") + after);
}

// Where a comma is before the decimals and no point between the thousands, the field ignores a point, and 1.5 would
// become 15.
function commaForPoint(e: InputEvent) {
  const { group, decimal } = signs();
  if (!e.data?.includes(".") || group === "." || decimal !== ",") return;
  e.preventDefault();
  e.stopImmediatePropagation();
  document.execCommand("insertText", false, e.data.replaceAll(".", ","));
}

// TypedNumber tells about every key. The field itself passes on a number when it loses the focus.
function TypedNumber({ text, number, onType }: { text: string; number: number; onType: (text: string, number: number, previous: string) => void }) {
  const isTyping = useRef(false);
  const previous = useRef(text);
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => input.current!.addEventListener("beforeinput", commaForPoint, true), []);
  useEffect(() => {
    if (isTyping.current) onType(text, number, previous.current);
    isTyping.current = false;
    previous.current = text;
  }, [text]);
  return <NumberField.Input ref={input} onInput={() => (isTyping.current = true)} />;
}

// inCalendarOf gives a day as a browser in this language shows it: 2026 is 2569 in Thailand.
const inCalendarOf = (locale: string, day: CalendarDate | CalendarDateTime) => toCalendar(day, createCalendar(new DateFormatter(locale).resolvedOptions().calendar as CalendarIdentifier));

const isOfDay = (type: string) => type === "year" || type === "month" || type === "day";

const yearNow = (day: CalendarDate | CalendarDateTime) => toCalendar(today(getLocalTimeZone()), day.calendar).year;

// ofThisCentury makes 2026 of a year that was typed as 26, and 1985 of 85: it is at most 20 years ahead.
function ofThisCentury(day: CalendarDate | CalendarDateTime, typed: string) {
  const now = yearNow(day);
  const year = now - (now % 100) + (/^0+$/.test(typed) ? 0 : day.year); // of 00 the picker makes the year 1
  return day.set({ year: year > now + 20 ? year - 100 : year });
}

const isDigit = (sign: string) => /^\p{Nd}$/u.test(sign);
// latin makes 3 of an Arabic or Hindi 3: in every script the ten digits stand one after the other.
const latin = (digit: string) => String([..."0123456789"].findIndex((_, i) => !isDigit(String.fromCodePoint(digit.codePointAt(0)! - i - 1))));

// useSigns lets a date be typed as people write it, such as "3/1/2026", "1. 3. 2026" or "1:30": the sign behind a number leads to the
// next part. The field by itself takes no notice of it, and makes the 31st of "3/1". onYear gets the digits that are typed into the year.
function useSigns(onYear?: (digits: string) => void) {
  const box = useRef<HTMLDivElement>(null);
  const tell = useLatest(onYear);
  useEffect(() => {
    const group = box.current;
    if (!group) return;
    const stop = new AbortController();
    let typed = ""; // the digits, since the keyboard came to this part
    const kindOf = (e: Event) => (e.target as HTMLElement).dataset.type;
    const begin = () => void (typed = "");
    const erase = (e: Event) => void (kindOf(e) === "year" && tell.current?.(""));
    const goOn = (e: Event) => {
      e.preventDefault();
      e.stopImmediatePropagation();
      const parts = [...group.querySelectorAll<HTMLElement>("[data-type]:not([data-type=literal])")];
      if (typed) parts[parts.indexOf(e.target as HTMLElement) + 1]?.focus();
    };
    const press = (e: KeyboardEvent) => {
      if (e.key === "Backspace" || e.key === "Delete") erase(e);
      else if (e.key === " " && kindOf(e)) goOn(e); // the field takes it for a press
    };
    const type = (e: InputEvent) => {
      const sign = e.data ?? "";
      if (e.inputType.startsWith("delete")) return erase(e);
      if (isDigit(sign)) {
        typed = (typed.length < 4 ? typed : "") + latin(sign);
        if (kindOf(e) === "year") tell.current?.(typed);
      } else if (e.inputType === "insertText" && /^[^\p{Nd}\p{L}]+$/u.test(sign)) goOn(e);
    };
    const { signal } = stop;
    group.addEventListener("focusin", begin, { signal });
    group.addEventListener("keydown", press, { signal, capture: true });
    group.addEventListener("beforeinput", type, { signal, capture: true });
    return () => stop.abort();
  }, []);
  return box;
}

function TimeParts(props: ComponentProps<typeof TimeField.Group>) {
  return (
    <TimeField.Group ref={useSigns()} {...props}>
      <TimeField.Input>{(segment) => <TimeField.Segment segment={segment} />}</TimeField.Input>
    </TimeField.Group>
  );
}

export function DateControl({
  mode,
  value,
  onChange,
  label,
  name,
  help,
  isInvalid,
}: {
  mode: "date" | "time" | "datetime";
  value: string;
  onChange: (v: string) => void;
  label?: ReactNode;
  name?: string;
  help?: ReactNode;
  isInvalid?: boolean;
}) {
  const { locale } = useLocale();
  const time = useMemo(() => parseLocalTime(value.slice(value.indexOf("T") + 1)), [value]);
  // What the picker shows when it is not the value: 26, which counts as 2026 already. It is in the calendar of the browser: on the way to
  // 2569 in Thailand there is a year before Christ, and whoever changes the calendar there loses a day.
  const [given, setGiven] = useState<{ text: string; date: CalendarDate | CalendarDateTime; isOpen: boolean }>();
  // The same object for the same text, or a part that was just deleted would come back.
  const date = useMemo(() => {
    if (given?.text === value) return given.date;
    const day = mode === "date" ? parseLocalDate(value) : parseLocalDateTime(value);
    return day && inCalendarOf(locale, day);
  }, [given, mode, value, locale]);
  // With minutes the picker gives a CalendarDateTime, else a CalendarDate.
  const textOf = (date: CalendarDate | CalendarDateTime) => {
    const d = toCalendar(date, new GregorianCalendar());
    return dayText(d) + ("hour" in d ? `T${pad2(d.hour)}:${pad2(d.minute)}:${pad2(d.second)}` : "");
  };
  const year = useRef<string>(undefined); // as somebody has typed it
  const box = useSigns((digits) => (year.current = digits));
  const pass = (picked: CalendarDate | CalendarDateTime | null) => {
    if (!picked) return onChange("");
    const [day, typed] = [inCalendarOf(locale, picked), year.current];
    const isShort = typed !== undefined && typed.length < 4 && day.year < 1000;
    const isFull = isShort && typed.length === 2 && !String(yearNow(day)).startsWith(typed); // 20 can still become 2026
    const text = textOf(isFull ? ofThisCentury(day, typed) : day);
    setGiven({ text, date: day, isOpen: isShort && !isFull });
    onChange(text);
  };
  // finish shows 2026 for 26 when somebody leaves the year, unless another part is still missing.
  const finish = useLatest(() => {
    if (!given || given.text !== value || given.date.year > 99 || year.current === undefined || year.current.length > 3) return;
    if (box.current?.querySelector("[data-placeholder], [data-not-held=true]")) return;
    setGiven(undefined);
    onChange(textOf(ofThisCentury(given.date, year.current)));
  });
  if (mode === "time") {
    return (
      <TimeField.Root className="w-full" aria-label={name} isInvalid={isInvalid} validationBehavior="aria" shouldForceLeadingZeros value={time} onChange={(t) => onChange(t ? `${pad2(t.hour)}:${pad2(t.minute)}` : "")}>
        {label}
        <TimeParts />
        {help}
      </TimeField.Root>
    );
  }
  const hasTime = mode === "datetime";
  return (
    <DatePicker.Root
      className="w-full"
      aria-label={name}
      granularity={hasTime ? "minute" : "day"}
      isInvalid={isInvalid}
      validationBehavior="aria"
      shouldForceLeadingZeros
      value={date}
      onChange={pass}
    >
      {({ state }) => (
        <>
          {label}
          <DateField.Group
            ref={box}
            fullWidth
            onBlur={() => setTimeout(() => finish.current())} // the picker first makes the last day of the month out of 31 April
            onKeyDownCapture={(e) => (e.key === "Control" || e.key === "Meta") && finish.current()} // for Ctrl+S
          >
            <DateField.Input>
              {/* The picker shows 31 April until somebody leaves the field, but does not pass it on. */}
              {(segment) => <DateField.Segment segment={segment} data-not-held={(isOfDay(segment.type) && segment.value !== date?.[segment.type]) || (segment.type === "year" && given?.text === value && given.isOpen && "short") || undefined} />}
            </DateField.Input>
            <DateField.Suffix>
              <DatePicker.Trigger>
                <DatePicker.TriggerIndicator />
              </DatePicker.Trigger>
            </DateField.Suffix>
          </DateField.Group>
          <DatePicker.Popover className="flex flex-col gap-3">
            <Calendar.Root>
              {inZone(
                <>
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
                </>
              )}
            </Calendar.Root>
            {hasTime && (
              <div className="flex items-center justify-between">
                <Label>Time</Label>
                {/* As a plain time: of one in another calendar, the field would make a new one with every drawing. */}
                <TimeField aria-label="Time" granularity="minute" shouldForceLeadingZeros value={time ?? undefined} onChange={(v) => v && state.setTimeValue(v)}>
                  <TimeParts variant="secondary" />
                </TimeField>
              </div>
            )}
          </DatePicker.Popover>
          {help}
        </>
      )}
    </DatePicker.Root>
  );
}

// DateRangeControl is the date filter: a button that opens presets and a calendar.
export function DateRangeControl({
  value,
  onChange,
  isWide,
}: {
  value: DayRange;
  onChange: (range: DayRange) => void;
  isWide?: boolean; // as wide as what it is in
}) {
  const selection = matchesPreset(value) ?? (value.start || value.end ? "custom" : null);
  // The calendar's last day is inclusive, the range's end is not.
  const start = parseLocalDate(startDay(value) ?? "");
  const end = parseLocalDate(endDay(value) ?? "");
  const [open, setOpen] = useState(false);
  const apply = (range: DayRange) => {
    onChange(range);
    setOpen(false);
  };
  return (
    <Popover isOpen={open} onOpenChange={setOpen}>
      <Button size="sm" variant="outline" fullWidth={isWide} className={isWide ? "justify-start" : undefined}>
        <CalendarIcon className="size-4" />
        {dayRangeLabel(value)}
      </Button>
      <Popover.Content aria-label="Dates" className="overflow-y-auto p-4">
        <div className="flex flex-wrap items-center gap-2 border-b border-border pb-3">
          {DAY_RANGE_DAYS.map((days) => (
            <Button
              key={days}
              size="sm"
              variant={selection === days ? "primary" : "outline"}
              aria-pressed={selection === days}
              onPress={() => apply(dayRange(days))}
            >
              {presetLabel(days)}
            </Button>
          ))}
          <Button
            size="sm"
            variant={selection === null ? "primary" : "ghost"}
            aria-pressed={selection === null}
            onPress={() => apply({})}
          >
            Any dates
          </Button>
        </div>
        <div className="pt-3">
          <RangeCalendar.Root
            value={start && end ? { start, end } : null}
            onChange={(range) => {
              if (range) apply(boundsOf(dayText(range.start), dayText(range.end)));
            }}
          >
            {inZone(
              <>
                <RangeCalendar.Header>
                  <RangeCalendar.NavButton slot="previous" />
                  <RangeCalendar.Heading />
                  <RangeCalendar.NavButton slot="next" />
                </RangeCalendar.Header>
                <RangeCalendar.Grid>
                  <RangeCalendar.GridHeader>{(day) => <RangeCalendar.HeaderCell>{day}</RangeCalendar.HeaderCell>}</RangeCalendar.GridHeader>
                  <RangeCalendar.GridBody>{(date) => <RangeCalendar.Cell date={date} />}</RangeCalendar.GridBody>
                </RangeCalendar.Grid>
              </>
            )}
          </RangeCalendar.Root>
        </div>
      </Popover.Content>
    </Popover>
  );
}

// What Chrome still calls by an old name. Every browser knows the new ones, too.
const RENAMED: Record<string, string> = {
  "Africa/Asmera": "Africa/Asmara",
  "America/Buenos_Aires": "America/Argentina/Buenos_Aires",
  "America/Catamarca": "America/Argentina/Catamarca",
  "America/Coral_Harbour": "America/Atikokan",
  "America/Cordoba": "America/Argentina/Cordoba",
  "America/Godthab": "America/Nuuk",
  "America/Indianapolis": "America/Indiana/Indianapolis",
  "America/Jujuy": "America/Argentina/Jujuy",
  "America/Louisville": "America/Kentucky/Louisville",
  "America/Mendoza": "America/Argentina/Mendoza",
  "Asia/Calcutta": "Asia/Kolkata",
  "Asia/Katmandu": "Asia/Kathmandu",
  "Asia/Rangoon": "Asia/Yangon",
  "Asia/Saigon": "Asia/Ho_Chi_Minh",
  "Atlantic/Faeroe": "Atlantic/Faroe",
  "Europe/Kiev": "Europe/Kyiv",
  "Pacific/Enderbury": "Pacific/Kanton",
  "Pacific/Ponape": "Pacific/Pohnpei",
  "Pacific/Truk": "Pacific/Chuuk",
};

const renamed = (name: string) => RENAMED[name] ?? name;
const readable = (name: string) => name.replaceAll("_", " ");

// Those that begin with "Etc" count the wrong way round: Etc/GMT+2 is two hours behind.
const zoneNames = () => [...new Set(Intl.supportedValuesOf("timeZone").map(renamed)), "UTC"].filter((name) => !name.startsWith("Etc/"));

// ZoneControl chooses a time zone, or "" for that of the browser.
export function ZoneControl({ value, onChange, label }: { value: string; onChange: (name: string) => void; label: ReactNode }) {
  const [names] = useState(() => [...new Set([...zoneNames(), value])].filter(Boolean).sort());
  const own = readable(renamed(new Intl.DateTimeFormat().resolvedOptions().timeZone));
  const time = useClock(() => formatTime(new Date(), known(value)));
  // "new york" finds "America/New York", and so does "york america". An old name finds the new one.
  const matches = (text: string, typed: string) => {
    const old = Object.keys(RENAMED).filter((name) => readable(RENAMED[name]) === text);
    const names = slugify([text, ...old].join(" "));
    return slugify(typed).split("-").every((word) => names.includes(word));
  };
  const options = [{ id: "", text: `Like the browser (${own})` }, ...names.map((name) => ({ id: name, text: readable(name) }))];
  return (
    <Autocomplete className="w-full" value={value} onChange={(name) => onChange(String(name ?? ""))}>
      {label}
      <Autocomplete.Trigger>
        <Autocomplete.Value />
        <Autocomplete.Indicator />
      </Autocomplete.Trigger>
      <Autocomplete.Popover aria-label="Time zones">
        <Autocomplete.Filter filter={matches}>
          {/* With a finger the keyboard of the phone would cover the list. */}
          <SearchField autoFocus={!matchMedia("(pointer: coarse)").matches} aria-label="Search for a time zone" variant="secondary">
            <SearchField.Group>
              <SearchField.SearchIcon />
              <SearchField.Input placeholder="City or region" />
              <SearchField.ClearButton />
            </SearchField.Group>
          </SearchField>
          <Virtualizer layout={ListLayout} layoutOptions={{ estimatedRowSize: 36 }}>
            <ListBox className="h-64 overflow-y-auto" items={options} renderEmptyState={() => <MutedText className="block p-3">There is no such time zone.</MutedText>}>
              {({ id, text }) => (
                <ListBox.Item id={id} textValue={text}>
                  {text}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              )}
            </ListBox>
          </Virtualizer>
        </Autocomplete.Filter>
      </Autocomplete.Popover>
      <Description>The admin shows in this zone when something was saved or goes live. It is {time} there now.</Description>
    </Autocomplete>
  );
}
