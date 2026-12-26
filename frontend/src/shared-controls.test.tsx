import { useState } from "react";
import { Label } from "@heroui/react";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, onTestFinished, test, vi } from "vitest";
import { DateControl, DateRangeControl, NumberControl, ZoneControl } from "./shared-controls";
import { setZone } from "./zone";

// open shows a number field, and returns it with all that it has passed on.
function open(start: number, limits: { min?: number; step?: number } = {}) {
  const passed: (number | null)[] = [];
  function Form() {
    const [value, setValue] = useState<number | null>(start);
    return <NumberControl name="Year" value={value} onChange={(n) => (passed.push(n), setValue(n))} {...limits} />;
  }
  render(<Form />);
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

test("a decimal in a field for whole numbers can be replaced", async () => {
  const { input, passed } = open(2.5, { step: 1 });
  const user = userEvent.setup();
  await user.clear(input);
  await user.type(input, "2");
  expect(input.value).toBe("2");
  await user.type(input, "7");
  expect(passed.at(-1)).toBe(27);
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
