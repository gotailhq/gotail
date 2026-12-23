import { screen, within } from "@testing-library/react";
import { expect, it, onTestFinished, vi } from "vitest";
import { currentPath, openAdmin } from "../test/admin";
import { answer } from "../test/server";

it("a screen that breaks leaves the sidebar", async () => {
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  onTestFinished(() => log.mockRestore());
  answer("get", "/pages", { rows: [null], total: 1 });
  await openAdmin("/pages");
  const main = within(await screen.findByRole("main"));
  expect(await main.findByText("Something went wrong on this screen")).toBeInTheDocument();
  expect(screen.getByRole("navigation", { name: "Admin sections" })).toBeInTheDocument();
});

it("a server that is away does not ask anybody to sign in again", async () => {
  const log = vi.spyOn(console, "error").mockImplementation(() => {});
  onTestFinished(() => log.mockRestore());
  await openAdmin("/pages", "away");
  expect(await screen.findByText("The database does not answer.")).toBeInTheDocument();
  expect(currentPath()).toBe("/pages");
});
