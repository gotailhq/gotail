import { fireEvent, render, screen } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { BlockEditor } from "./block-editor";
import { PrimitiveEditor } from "./primitives";

it("a switch in a block says what it is set to", () => {
  const { rerender } = render(<PrimitiveEditor kind="checkbox" name="Important" value={undefined} onChange={() => {}} />);
  expect(screen.getByRole("switch", { name: "Important" })).not.toBeChecked();
  expect(screen.getByText("No")).toBeInTheDocument();
  rerender(<PrimitiveEditor kind="checkbox" name="Important" value onChange={() => {}} />);
  expect(screen.getByText("Yes")).toBeInTheDocument();
});

it("a decimal keeps every digit, and takes the comma of the reader's language", () => {
  const onChange = vi.fn();
  render(<BlockEditor view={{ type: "price", label: "Price", kind: "decimal" }} value="0.10" onChange={onChange} />);
  const price = screen.getByRole("textbox", { name: "Price" });
  expect(price).toHaveValue("0.10");
  fireEvent.change(price, { target: { value: "12345678901234567890.50" } });
  expect(onChange).toHaveBeenLastCalledWith("12345678901234567890.50");
  vi.spyOn(Number.prototype, "toLocaleString").mockReturnValue("1,5");
  fireEvent.change(price, { target: { value: "2,50" } });
  expect(onChange).toHaveBeenLastCalledWith("2.50");
  vi.restoreAllMocks();
});
