import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { openAdmin } from "../test/admin";
import { answer } from "../test/server";

const HOUR = 60 * 60_000;
const part = (value: string) => ({ type: "text", value });
const parts = (...words: string[]) => JSON.stringify({ items: words.map(part) });

function serve() {
  const stored: Record<string, string> = { title: "News", headline: "Old", body: parts("one", "two") };
  let version = 1;
  let by = { by: "Ada Admin", own: true };
  let isGone = false;
  const opened = answer("get", "/pages/5", () =>
    isGone
      ? Response.json({ error: "page not found" }, { status: 404 })
      : {
          page: { id: 5, title: stored.title, type: "models.Article", type_label: "Article", live: false, numchild: 0 },
          crumbs: [],
          review: null,
          version: `v${version}`,
          changed: { ...by, at: new Date().toISOString() },
          fields: [
            { name: "title", label: "Title", kind: "text", value: stored.title },
            { name: "headline", label: "Headline", kind: "text", value: stored.headline },
            { name: "body", label: "Body", kind: "stream", value: stored.body, allowed_blocks: [{ type: "text", kind: "text", label: "Text" }] },
          ],
        }
  );
  const saves = answer("put", "/pages/5", ({ body, query }) => {
    if (query !== `?version=v${version}`) return Response.json({ error: "This has changed since you opened it." }, { status: 412 });
    Object.assign(stored, body);
    by = { by: "Ada Admin", own: true };
    return { version: `v${++version}` };
  });
  const compared = answer("post", "/pages/5/changes", { changes: [{ label: "Title", status: "changed", old: "News", new: "Big news" }] });
  return {
    opened, saves, compared, stored,
    change: (values: Record<string, string>, own = false) => {
      Object.assign(stored, values);
      by = { by: "Ines Crane", own };
      version++;
    },
    remove: () => (isGone = true),
  };
}

const passes = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const box = (name: string) => screen.getByRole("textbox", { name });
const words = () => screen.getAllByRole("textbox", { name: "Text" }).map((b) => (b as HTMLInputElement).value);

beforeEach(() => void vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] }));
afterEach(() => void vi.useRealTimers());

it("shows what somebody else has saved, as long as there are no unsaved edits", async () => {
  const site = serve();
  await openAdmin("/pages/5");
  await screen.findByRole("textbox", { name: "Headline" });
  site.change({ headline: "New" });
  await passes(20_000);
  expect(await screen.findByText("Ines Crane changed this page. This is the new version.")).toBeInTheDocument();
  expect(box("Headline")).toHaveValue("New");
  expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument();
});

it("tells of a change while there are unsaved edits, and joins the two", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  await user.type(screen.getAllByRole("textbox", { name: "Text" })[1], "!");
  site.change({ title: "Big news", body: parts("ONE", "two", "three") });
  await passes(20_000);
  expect(await screen.findByText("Ines Crane changed this page just now.")).toBeInTheDocument();
  expect(box("Title")).toHaveValue("News");

  await user.click(screen.getByRole("button", { name: "Save draft" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Ines Crane changed this page" }));
  expect(site.saves).toHaveLength(0);
  expect(await dialog.findByRole("list", { name: "Changes" })).toBeInTheDocument();
  expect(site.compared[0].body).toEqual({ title: "News", headline: "Old", body: parts("one", "two") });
  expect(dialog.getByText("None of this touches your edits. If you keep them, these changes come in as well.")).toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Keep my edits" }));
  expect(box("Title")).toHaveValue("Big news");
  expect(box("Headline")).toHaveValue("Older");
  expect(words()).toEqual(["ONE", "two!", "three"]);
  expect(screen.queryByText("Ines Crane changed this page just now.")).not.toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "Save draft" }));
  expect(await screen.findByText("Draft saved")).toBeInTheDocument();
  expect(site.stored).toEqual({ title: "Big news", headline: "Older", body: parts("ONE", "two!", "three") });
  await passes(20_000);
  expect(screen.queryByRole("button", { name: "See what changed" })).not.toBeInTheDocument();
});

it("asks when a save is refused, and names what both have changed", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.change({ title: "Big news", headline: "New" });
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Ines Crane changed this page" }));
  expect(site.saves).toHaveLength(1);
  expect(dialog.getByText(/^You have also changed Headline\./)).toBeInTheDocument();
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Discard my edits" }));
  expect(box("Title")).toHaveValue("Big news");
  expect(box("Headline")).toHaveValue("New");
  expect(screen.queryByText("Unsaved edits")).not.toBeInTheDocument();
});

it("knows a change from another window of the same account", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.change({ title: "Big news" }, true);
  await passes(20_000);
  expect(await screen.findByText("You changed this page in another window just now.")).toBeInTheDocument();
});

it("says that the page is gone, and keeps the unsaved edits on the screen", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.remove();
  await passes(20_000);
  expect(await screen.findByText("This page has been deleted, so your edits cannot be saved.")).toBeInTheDocument();
  expect(box("Headline")).toHaveValue("Older");
});

it("does not ask while nobody is at the screen", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.click(await screen.findByRole("textbox", { name: "Headline" }));
  await passes(HOUR);
  const asked = site.opened.length;
  expect(asked).toBeLessThan(20);
  await passes(HOUR);
  expect(site.opened).toHaveLength(asked);
  await user.keyboard("x");
  await passes(20_000);
  await waitFor(() => expect(site.opened).toHaveLength(asked + 1));
});
