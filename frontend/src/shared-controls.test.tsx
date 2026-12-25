import { useState } from "react";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, test } from "vitest";
import { NumberControl } from "./shared-controls";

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
