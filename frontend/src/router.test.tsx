import { screen, within } from "@testing-library/react";
import { expect, it, onTestFinished, vi } from "vitest";
import { openAdmin } from "../test/admin";
import { answer } from "../test/server";

it("a screen that breaks leaves the sidebar", async () => {
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  onTestFinished(() => log.mockRestore());
  answer("get", "/pages", {});
  await openAdmin("/pages");
  const main = within(await screen.findByRole("main"));
  expect(await main.findByText("Something went wrong on this screen")).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Admin sections" })).toBeInTheDocument();
});
