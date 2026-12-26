import { act, fireEvent, render, screen } from "@testing-library/react";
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

it("a choice that is not offered any more can still be unticked", async () => {
  const onChange = vi.fn();
  const view = { type: "days", label: "Days", kind: "multi_choice", options: [{ value: "mon", label: "Monday" }, { value: "tue", label: "Tuesday" }] };
  render(<BlockEditor view={view} value={["mon", "sunday"]} onChange={onChange} />);
  expect(screen.getAllByRole("checkbox")).toHaveLength(3);
  await userEvent.click(screen.getByRole("checkbox", { name: "sunday" }));
  expect(onChange).toHaveBeenLastCalledWith(["mon"]);
});

it("a choice can be taken back", async () => {
  const onChange = vi.fn();
  const view = { type: "day", label: "Day", kind: "choice", options: [{ value: "mon", label: "Monday" }, { value: "tue", label: "Tuesday" }] };
  render(<BlockEditor view={view} value="mon" onChange={onChange} />);
  await userEvent.click(screen.getByRole("button", { name: /Day/ }));
  await userEvent.click(screen.getByRole("option", { name: "— Choose —" }));
  expect(onChange).toHaveBeenLastCalledWith("");
});

it("the room that is left is said when somebody pauses, and not after every letter", () => {
  vi.useFakeTimers();
  const view = { type: "char", label: "Name", kind: "text", max_length: 10 };
  const { rerender } = render(<BlockEditor view={view} value="harbour" onChange={() => {}} />);
  const type = (value: string, pause: number) => {
    rerender(<BlockEditor view={view} value={value} onChange={() => {}} />);
    act(() => void vi.advanceTimersByTime(pause));
  };
  type("harbours", 200);
  type("harbours,", 200);
  expect(screen.getByRole("status")).toBeEmptyDOMElement();
  expect(screen.getByRole("textbox", { name: "Name" })).toHaveAccessibleDescription("1 character left");
  type("harbours,", 1000);
  expect(screen.getByRole("status")).toHaveTextContent("1 character left");
  vi.useRealTimers();
});
