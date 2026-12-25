import { fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { BlockEditor } from "./blocks/block-editor";

const important = { type: "boolean", label: "Important", kind: "checkbox" };

it("a switch that is a block of its own says what it is set to, because its name is in the head", () => {
  const { rerender } = render(<BlockEditor view={important} value={undefined} onChange={() => {}} />);
  expect(screen.getByRole("switch", { name: "Important" })).not.toBeChecked();
  expect(screen.getByText("No")).toBeInTheDocument();
  rerender(<BlockEditor view={important} value onChange={() => {}} />);
  expect(screen.getByText("Yes")).toBeInTheDocument();
});

it("a switch inside a block has its name beside it, like one in a form", async () => {
  const onChange = vi.fn();
  render(<BlockEditor view={{ type: "struct.fact", label: "Fact", kind: "struct", fields: [{ name: "important", label: "Important", block: important }] }} value={{ text: "Built in 1968" }} onChange={onChange} />);
  expect(screen.getAllByText("Important")).toHaveLength(1);
  expect(screen.queryByText("No")).toBeNull();
  await userEvent.click(screen.getByText("Important"));
  expect(onChange).toHaveBeenLastCalledWith({ text: "Built in 1968", important: true });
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
