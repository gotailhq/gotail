import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";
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

describe("a screen that is opened for the first time", () => {
  const openImages = async () => {
    answer("get", "/media", { images: [], total: 0 });
    const user = await openAdmin("/media");
    await screen.findByText("No images yet");
    return user;
  };

  it("takes the place of the one before when its data is there", async () => {
    let go = () => {};
    const gate = new Promise<void>((open) => (go = open));
    answer("get", "/documents", async () => (await gate, Response.json({ documents: [], total: 0 })));
    const user = await openImages();
    await user.click(screen.getByRole("link", { name: "Documents" }));
    expect(screen.getByText("No images yet")).toBeInTheDocument();
    go();
    await screen.findByText("No documents yet");
    expect(screen.queryByText("No images yet")).not.toBeInTheDocument();
  });

  it("does not wait long for a slow answer", async () => {
    answer("get", "/documents", () => new Promise(() => {}));
    const user = await openImages();
    await user.click(screen.getByRole("link", { name: "Documents" }));
    expect(await screen.findByRole("heading", { name: "Documents" })).toBeInTheDocument();
  });

  it("asks once when it fails, and again when it is opened again", async () => {
    const asked = answer("get", "/documents", { error: "The disk is asleep" }, 400);
    const user = await openImages();
    const open = () => user.click(screen.getByRole("link", { name: "Documents" }));
    await open();
    await screen.findByText("The disk is asleep");
    expect(asked).toHaveLength(1);
    await user.click(screen.getByRole("link", { name: "Images" }));
    await new Promise((done) => setTimeout(done, 1500));
    await open();
    await waitFor(() => expect(asked).toHaveLength(2));
  });
});
