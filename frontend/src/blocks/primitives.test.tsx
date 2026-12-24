import { render, screen } from "@testing-library/react";
import { expect, it } from "vitest";
import { PrimitiveEditor } from "./primitives";

it("a switch in a block says what it is set to", () => {
  const { rerender } = render(<PrimitiveEditor kind="checkbox" name="Important" value={undefined} onChange={() => {}} />);
  expect(screen.getByRole("switch", { name: "Important" })).not.toBeChecked();
  expect(screen.getByText("No")).toBeInTheDocument();
  rerender(<PrimitiveEditor kind="checkbox" name="Important" value onChange={() => {}} />);
  expect(screen.getByText("Yes")).toBeInTheDocument();
});
