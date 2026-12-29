import { useState } from "react";
import { Label } from "@heroui/react";
import { act, cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { I18nProvider } from "react-aria";
import { expect, onTestFinished, test, vi } from "vitest";
import { DateControl, DateRangeControl, NumberControl, numberIn, ZoneControl } from "./shared-controls";
import { setZone } from "./zone";

// open shows a number field, and returns it with all that it has passed on.
function open(start: unknown, limits: { min?: number; step?: number } = {}, locale = "en-US") {
  const passed: unknown[] = [];
  function Form() {
    const [value, setValue] = useState<unknown>(start);
    return <NumberControl name="Year" value={value} onChange={(n) => (passed.push(n), setValue(n))} {...limits} />;
  }
  render(<Form />, { wrapper: ({ children }) => <I18nProvider locale={locale}>{children}</I18nProvider> });
  return { input: screen.getByRole<HTMLInputElement>("textbox", { name: "Year" }), passed };
}

test("a number is passed on at every key, and tidied up at the end", async () => {
  const { input, passed } = open(10);
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "1200.50");
  expect(passed).toEqual([null, 1, 12, 120, 1200, 1200.5]);
  expect(input.value).toBe("1200.50");
  await user.tab();
  expect(input.value).toBe("1,200.5");
  expect(passed.at(-1)).toBe(1200.5);
});

test("Home and End are for the caret, and leave the number alone", async () => {
  const { input, passed } = open(1250, { min: 0 });
  const user = userEvent.setup();
  await user.click(input);
  await user.keyboard("{Home}{End}");
  expect(passed).toEqual([]);
  expect(input.value).toBe("1,250");
});

test("the wheel scrolls the page, and leaves the number alone", async () => {
  const { input, passed } = open(100);
  await userEvent.setup().click(input);
  expect(fireEvent.wheel(input, { deltaY: 100 })).toBe(true); // nobody has kept it from the page
  expect(input.value).toBe("100");
  expect(passed).toEqual([]);
});

test("a whole number that JavaScript would round keeps all of its digits", async () => {
  const { input, passed } = open(10, { step: 1 });
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "1,234,567,890,123,456,788");
  expect(input.value).toBe("1,234,567,890,123,456,788");
  expect(passed.at(-1)).toBe(1234567890123456788n);
  await user.tab();
  const plain = screen.getByRole<HTMLInputElement>("textbox", { name: "Year" });
  expect(plain.value).toBe("1234567890123456788");
  await user.type(plain, "{Backspace}9");
  expect(passed.at(-1)).toBe(1234567890123456789n);
  await user.clear(plain);
  expect(passed.at(-1)).toBeNull();
  await user.type(plain, "-12");
  expect(passed.at(-1)).toBe(-12);
  expect(plain).toHaveFocus();
});

test.each([
  ["uk-UA", "1 234 567 890 123 456 788"],
  ["fr-FR", "-1 234 567 890 123 456 788"],
  ["de-CH", "1’234’567’890’123’456’788"],
])("in %s it may be %s", async (locale, text) => {
  const user = userEvent.setup();
  for (const start of [null, 9007199254740993n]) {
    for (const isPasted of [false, true]) {
      const { input, passed } = open(start, { step: 1 }, locale);
      await user.clear(input);
      if (isPasted) await user.paste(text);
      else await user.type(input, text);
      expect(passed.at(-1)).toBe(BigInt(text.replace(/[ ’]/g, "")));
      cleanup();
    }
  }
});

test("after a large number Enter sends the form, and the keyboard stays", async () => {
  const [passed, sent]: unknown[][] = [[], []];
  function Form() {
    const [value, setValue] = useState<unknown>(5);
    return (
      <form onSubmit={(e) => (e.preventDefault(), sent.push(value))}>
        <NumberControl name="Post" step={1} value={value} onChange={(n) => (passed.push(n), setValue(n))} />
        <button>Save</button>
      </form>
    );
  }
  render(<Form />);
  const input = screen.getByRole<HTMLInputElement>("textbox", { name: "Post" });
  const user = userEvent.setup();
  await user.tripleClick(input);
  await user.keyboard("1234567890123456788{Enter}");
  expect(sent).toEqual([1234567890123456788n]);
  await user.keyboard("{ArrowUp}{ArrowDown}{ArrowDown}");
  expect(input).toHaveFocus();
  expect(input.value).toBe("1234567890123456788");
  await user.keyboard("{Backspace}9{Enter}");
  expect(sent.at(-1)).toBe(1234567890123456789n);
  await user.tab();
  expect(screen.getByRole<HTMLInputElement>("textbox", { name: "Post" }).value).toBe("1234567890123456789");
  expect(passed.at(-1)).toBe(1234567890123456789n);
});

test("what is not a number yet leaves the one from before", async () => {
  const { input, passed } = open(10);
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "-");
  expect(passed.at(-1)).toBe(10);
  await user.type(input, "3");
  expect(passed.at(-1)).toBe(-3);
  await user.type(input, "{Backspace}");
  await user.tab();
  expect(input.value).toBe("10");
  expect(passed.at(-1)).toBe(10);
});

test.each([
  ["1,5", 1.5, "1.5"],
  ["12,50", 12.5, "12.5"],
  ["-0,25", -0.25, "-0.25"],
  ["1,500", 1500, "1,500"],
  ["1,500.5", 1500.5, "1,500.5"],
])("%s is %d in an English browser", async (text, number, shown) => {
  for (const start of [10, 15]) {
    const { input, passed } = open(start);
    const user = userEvent.setup();
    await user.clear(input);
    await user.type(input, text);
    expect(passed.at(-1)).toBe(number);
    await user.tab();
    expect(passed.at(-1)).toBe(number);
    expect(input.value).toBe(shown);
    cleanup();
  }
});

test.each([
  [1234, "5", 12345],
  [1234, "{Backspace}", 123],
  [1234, "{Backspace}{Backspace}{Backspace}5", 15],
  [-1234567, "{Backspace}{Backspace}", -12345],
  [1234.5, "6", 1234.56],
  [1234, "{Control>}a{/Control}1,5", 1.5], // typed by somebody, and not shown by the field
  [1, ",5", 1.5],
])("%d and then the keys %s is %d", async (start, keys, number) => {
  const { input, passed } = open(start);
  const user = userEvent.setup();
  await user.click(input);
  input.setSelectionRange(input.value.length, input.value.length);
  await user.keyboard(keys);
  expect(passed.at(-1)).toBe(number);
  await user.tab();
  expect(passed.at(-1)).toBe(number);
});

test("a number just below zero keeps its sign", async () => {
  function Form() {
    const [text, setText] = useState(""); // as a form has it
    return <NumberControl name="Longitude" value={text} onChange={(n) => setText(String(n ?? ""))} />;
  }
  render(<Form />);
  const input = screen.getByRole<HTMLInputElement>("textbox", { name: "Longitude" });
  await userEvent.type(input, "-0.1278");
  expect(input.value).toBe("-0.1278");
  await userEvent.tab();
  expect(input.value).toBe("-0.1278");
});

test("a number that is being typed is not called wrong before it is finished", async () => {
  const { input } = open(2025, { min: 1900, step: 1 });
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "18");
  expect(input).not.toHaveAttribute("aria-invalid", "true");
  await user.tab();
  expect(input).toHaveAttribute("aria-invalid", "true");
});

test.each([
  ["12,50", "12.50"],
  ["0,99", "0.99"],
  ["12.50 €", "12.50"],
  ["€12,50", "12.50"],
  ["$1,250.00", "1250.00"],
  ["1.250,00 €", "1250.00"],
  ["1 250,00 zł", "1250.00"],
  ["CHF 1’250.50", "1250.50"],
  ["Fr. 12.–", "12"],
  ["1,250,000", "1250000"],
  ["1.250.000,5", "1250000.5"],
  ["1,500", "1500"],
  ["1.500", "1.500"], // as it would be typed
  ["− 12,5", "-12.5"],
  ["-$3.20", "-3.20"],
  ["12.50 EUR/kg", "12.50"],
  ["0,125 kg", "0.125"], // no thousands begin with 0
  ["-0.125", "-0.125"],
])("%s is pasted as %s", (text, want) => expect(numberIn(text, false)).toBe(want));

test.each(["", "abc", "10\t20", "12 50", "2026-03-01", "10:30", "12.50 - 15.00", "(12.50)", ".5", "1,2.3,4", "A-12"])("%j is not one number", (text) => expect(numberIn(text, false)).toBeUndefined());

test("a field for whole numbers takes 1.250 for a thousand and more", () => {
  expect(numberIn("1.250", true)).toBe("1250");
  expect(numberIn("1,250", true)).toBe("1250");
  expect(numberIn("1,250.00", true)).toBe("1250");
  expect(numberIn("3,00 €", true)).toBe("3");
  expect(numberIn("2,5", true)).toBe("2.5"); // which it refuses
});

test("a decimal in a field for whole numbers can be replaced", async () => {
  const { input, passed } = open(2.5, { step: 1 });
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "2");
  expect(input.value).toBe("2");
  await user.type(input, "7");
  expect(passed.at(-1)).toBe(27);
});

// typeDate types into an empty field, or into the one that begins with start, and returns what is passed on until somebody goes on with Tab.
async function typeDate(mode: "date" | "time" | "datetime", text: string, { locale = "en-US", start = "", part = 0, stays = false } = {}) {
  let last = start;
  function Form() {
    const [value, setValue] = useState(start);
    return <DateControl mode={mode} name="Starts" value={value} onChange={(v) => ((last = v), setValue(v))} />;
  }
  const { container } = render(<Form />, { wrapper: ({ children }) => <I18nProvider locale={locale}>{children}</I18nProvider> });
  const user = userEvent.setup();
  await user.click(container.querySelectorAll("[data-type]:not([data-type=literal])")[part]);
  await user.keyboard(text);
  if (stays) return last;
  await user.tab();
  await act(() => new Promise((done) => setTimeout(done)));
  return last;
}

test.each([
  ["en-US", "3/1/2026"],
  ["en-US", "03/01/2026"],
  ["en-US", "3/1/26"],
  ["en-GB", "1/3/26"],
  ["es-ES", "1/3/2026"],
  ["nl-NL", "1-3-2026"],
  ["cs-CZ", "1. 3. 2026"],
  ["pl-PL", "1.03.2026"],
  ["sv-SE", "2026-03-01"],
  ["sv-SE", "26-3-1"],
  ["th-TH", "01/03/2569"],
  ["th-TH", "1/3/2569"],
  ["th-TH", "1/3/69"],
  ["de-DE", "1 3 2026"],
  ["en-GB", "1 3 26"],
])("in %s a date can be typed as %s", async (locale, text) => expect(await typeDate("date", text, { locale })).toBe("2026-03-01"));

test("a short year is one of the last 80 or the next 20 years, and one with four digits is what it is", async () => {
  vi.useFakeTimers({ now: new Date("2026-12-28T12:00:00Z"), toFake: ["Date"] });
  onTestFinished(() => void vi.useRealTimers());
  expect(await typeDate("date", "8/24/46")).toBe("2046-08-24");
  expect(await typeDate("date", "8/24/79")).toBe("1979-08-24");
  expect(await typeDate("date", "8/24/00")).toBe("2000-08-24");
  expect(await typeDate("date", "8/24/0079")).toBe("0079-08-24");
  expect(await typeDate("date", "27", { start: "2025-08-24", part: 2 })).toBe("2027-08-24");
  expect(await typeDate("date", "4/31/26")).toBe("2026-04-30"); // as the picker does it with 4/31/2026
  expect(await typeDate("date", "۰۰/۱/۵", { locale: "fa-IR" })).toBe("2021-03-25"); // the year 1400 there
  // On a phone somebody taps on "Save" before anything else knows that the field was left.
  expect(await typeDate("date", "8/24/27", { stays: true })).toBe("2027-08-24");
  expect(await typeDate("date", "8/24/20", { stays: true })).toBe("0020-08-24"); // it can still become 2027
});

test("whoever only goes through a date of the first century with the Tab key does not change it", async () => {
  expect(await typeDate("date", "{Tab}{Tab}", { start: "0079-08-24" })).toBe("0079-08-24");
});

test.each([
  ["en-US", "1:30 PM", "13:30"],
  ["en-US", "11:05 AM", "11:05"],
  ["en-GB", "1:30", "01:30"],
  ["en-GB", "13:30", "13:30"],
  ["fi-FI", "2.15", "02:15"],
  ["en-GB", "1 30", "01:30"],
])("in %s a time can be typed as %s", async (locale, text, want) => {
  expect(await typeDate("time", text, { locale })).toBe(want);
});

test("a date and its time can be typed in one go", async () => {
  expect(await typeDate("datetime", "3/1/26, 9:05 PM")).toBe("2026-03-01T21:05:00");
  expect(await typeDate("datetime", "3/1/26 9:05 PM")).toBe("2026-03-01T21:05:00");
  expect(await typeDate("datetime", "1.3.26 14:30", { locale: "de-DE" })).toBe("2026-03-01T14:30:00");
});

test.each(["en-US", "th-TH", "fa-IR"])("in %s the calendar of a date with its time opens, and the time can be changed there", async (locale) => {
  let last = "";
  function Form() {
    const [value, setValue] = useState("2026-05-20T09:00:00");
    return <DateControl mode="datetime" name="When" value={value} onChange={(v) => ((last = v), setValue(v))} />;
  }
  render(<Form />, { wrapper: ({ children }) => <I18nProvider locale={locale}>{children}</I18nProvider> });
  const user = userEvent.setup();
  await user.click(document.querySelector("button")!);
  const hour = screen.getByRole("dialog").querySelector<HTMLElement>("[data-type=hour]")!;
  await user.click(hour);
  await user.keyboard("8");
  expect(last).toBe("2026-05-20T08:00:00");
});

test.each([
  ["date and a time", <DateControl mode="datetime" name="When" value="" onChange={() => {}} />, /^Calendar/],
  ["filter by dates", <DateRangeControl value={{}} onChange={() => {}} />, "Any dates"],
])("the calendar of a %s marks the day that is today in the zone of the admin", async (_, control, name) => {
  vi.useFakeTimers({ now: new Date("2026-12-28T23:30:00Z"), toFake: ["Date"] }); // the next day already in the browser of the tests
  onTestFinished(() => (setZone(), void vi.useRealTimers()));
  setZone("America/New_York");
  render(control);
  await userEvent.click(screen.getByRole("button", { name }));
  expect(screen.getByRole("button", { name: /^Today, / })).toHaveAccessibleName(/28/);
});

test.each([
  ["new york", "America/New York"],
  [" NEW_YORK ", "America/New York"],
  ["São Paulo", "America/Sao Paulo"],
  ["St. John's", "America/St Johns"],
  ["kiev", "Europe/Kyiv"],
])("the search for a time zone finds %s", async (typed, found) => {
  render(<ZoneControl label={<Label>Time zone</Label>} value="Asia/Tokyo" onChange={() => {}} />);
  await userEvent.click(screen.getByRole("button", { name: /Time zone/ }));
  await userEvent.type(screen.getByRole("searchbox"), typed);
  expect(screen.getAllByRole("option").map((option) => option.textContent)).toEqual([found]);
});
