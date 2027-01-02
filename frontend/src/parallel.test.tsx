import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { openAdmin } from "../test/admin";
import { answer } from "../test/server";

const HOUR = 60 * 60_000;
const part = (value: string) => ({ type: "text", value });
const parts = (...words: string[]) => JSON.stringify({ items: words.map(part) });

const waiting = { status: "waiting", submitted_by: "Ines Crane", submitted_at: "", own: false };

function serve() {
  const stored: Record<string, string> = { title: "News", headline: "Old", body: parts("one", "two") };
  let version = 1;
  let by = { by: "Ada Admin", own: true };
  let isGone = false;
  let trashed: number | undefined; // its entry in the trash bin, for those who may restore it
  let live = false;
  const labels = { headline: "Headline", raw: "Raw" };
  let review: object | null = null;
  const refusal = (status: number, error: string) => Response.json({ error }, { status });
  const outdated = () => refusal(412, "This has changed since you opened it.");
  const record = () => ({
    page: { id: 5, title: stored.title, type: "models.Article", type_label: "Article", live, numchild: 0 },
    crumbs: [],
    review,
    version: `v${version}`,
    changed: { ...by, at: new Date().toISOString() },
    fields: [
      { name: "title", label: "Title", kind: "text", value: stored.title },
      { name: "headline", label: labels.headline, kind: "text", value: stored.headline },
      { name: "body", label: "Body", kind: "stream", value: stored.body, allowed_blocks: [{ type: "text", kind: "text", label: "Text" }, { type: "raw", kind: "none", label: labels.raw }] },
    ],
  });
  const change = (values: Record<string, string>, own = false) => {
    Object.assign(stored, values);
    by = { by: "Ines Crane", own };
    version++;
  };
  const opened = answer("get", "/pages/5", () => (isGone ? Response.json({ error: "This page no longer exists.", trashed }, { status: 404 }) : record()));
  let duringSave = () => {};
  const saves = answer("put", "/pages/5", ({ body, query }) => {
    if (isGone) return refusal(404, "This page no longer exists.");
    if (query !== `?version=v${version}`) return outdated();
    change({ ...body, title: body.title.trim() }, true);
    by.by = "Ada Admin";
    duringSave();
    return record();
  });
  const acted: string[] = [];
  for (const [action, needsVersion] of [["approve", true], ["publish", true], ["submit", true], ["send-back", true], ["unpublish", false]] as const)
    answer("post", `/pages/5/${action}`, ({ query, body }) => {
      if (needsVersion && query !== `?version=v${version}`) return outdated();
      acted.push([action, body.note ?? body.comment].filter(Boolean).join(" "));
      live = action !== "unpublish";
      review = null;
      return {};
    });
  const compared = answer("post", "/pages/5/changes", () => ({ changes: [{ label: "Title", status: "changed", old: "News", new: stored.title }] }));
  return {
    opened, saves, compared, stored, labels, change, acted,
    remove: (gone = true, entry?: number) => void ([isGone, trashed] = [gone, entry]),
    duringSave: (then: () => void) => (duringSave = then),
    review: (next: object | null, online = false) => {
      review = next;
      live = online;
    },
  };
}

const passes = (ms: number) => act(() => vi.advanceTimersByTimeAsync(ms));
const box = (name: string) => screen.getByRole("textbox", { name });
const words = () => screen.getAllByRole("textbox", { name: "Text" }).map((b) => (b as HTMLInputElement).value);

beforeEach(() => void vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", "Date"] }));
afterEach(() => void vi.useRealTimers());

// notice waits for a sentence above the buttons, which a screen reader says as well.
const notice = (text: string) => waitFor(() => expect(screen.getAllByRole("status").map((one) => one.textContent).join("\n")).toContain(text));

it("shows what somebody else has saved, as long as there are no unsaved edits", async () => {
  const site = serve();
  await openAdmin("/pages/5");
  await screen.findByRole("textbox", { name: "Headline" });
  site.change({ headline: "New" });
  await passes(20_000);
  expect(await screen.findByText("Ines Crane changed this page. This is the new version.")).toBeInTheDocument();
  expect(box("Headline")).toHaveValue("New");
  expect(screen.getByText("Unsaved edits")).not.toBeVisible();
});

it("shows the fields as the server describes them now, also when what is in them is the same", async () => {
  const { labels } = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Title" }), "!");
  Object.assign(labels, { headline: "Kicker", raw: "Code" });
  await passes(20_000);
  expect(await screen.findByRole("textbox", { name: "Kicker" })).toHaveValue("Old");
  expect(box("Title")).toHaveValue("News!");
  await user.click(screen.getByRole("button", { name: "Add block" }));
  expect(screen.getByRole("option", { name: "Code" })).toBeInTheDocument();
});

it("tells of a change while there are unsaved edits, and joins the two", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  await user.type(screen.getAllByRole("textbox", { name: "Text" })[1], "!");
  site.change({ title: "Big news", body: parts("ONE", "two", "three") });
  await passes(20_000);
  await notice("Ines Crane changed this page just now.");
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
  expect(screen.queryByText(/^Ines Crane changed this page/)).not.toBeInTheDocument();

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
  expect(screen.getByText("Unsaved edits")).not.toBeVisible();
});

it("knows a change from another window of the same account", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.change({ title: "Big news" }, true);
  await passes(20_000);
  await notice("You changed this page in another window just now.");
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

it("says so when a page is gone that somebody saves, until it is back", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.remove();
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  expect(await screen.findByText("This page has been deleted, so your edits cannot be saved.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Submit/ }));
  await user.click(await screen.findByRole("button", { name: "Submit" }));
  expect(await screen.findByText("This page has been deleted.")).toBeInTheDocument(); // the dialog covers the line below
  await user.click(screen.getByRole("button", { name: "Cancel" }));

  site.remove(false);
  await passes(20_000);
  await waitFor(() => expect(screen.queryByText(/has been deleted/)).not.toBeInTheDocument());
  expect(screen.queryByText("This page no longer exists.")).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await waitFor(() => expect(site.stored.headline).toBe("Older"));
});

it("restores a page from the trash bin right there, keeps the edits and saves them", async () => {
  const site = serve();
  let isRefused = true;
  const restored = answer("post", "/trash/12/restore", () => {
    if (isRefused) return Response.json({ error: "The server is out of disk space." }, { status: 507 });
    site.remove(false);
    return { url: "/pages/5", is_draft: true };
  });
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.remove(true, 12);
  await passes(20_000);
  await notice("This page is in the trash bin. Restore it to save your edits.");
  await user.click(screen.getByRole("button", { name: "Restore" }));
  expect(await screen.findByText("The server is out of disk space.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Restore" })).toBeEnabled();

  isRefused = false;
  await user.click(screen.getByRole("button", { name: "Restore" }));
  expect(await screen.findByText("It is back")).toBeInTheDocument();
  expect(screen.getByText("It is a draft, because your group may not publish pages.")).toBeInTheDocument();
  expect(screen.queryByText(/is in the trash bin/)).not.toBeInTheDocument();
  expect(restored).toHaveLength(2);
  expect(box("Headline")).toHaveValue("Older");
  expect(screen.getByRole("button", { name: "Save draft" })).toHaveFocus(); // the button that had the keyboard is gone
  await user.keyboard("{Enter}");
  await waitFor(() => expect(site.stored.headline).toBe("Older"));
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

it("says nothing about the own save, also while it is typed on", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Title" }), " ");
  await user.type(box("Headline"), "er");
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await user.type(box("Headline"), "!");
  await screen.findByText("Draft saved");
  expect(box("Title")).toHaveValue("News"); // as the server has stored it
  await passes(20_000);
  expect(screen.queryByText(/in another window/)).not.toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await waitFor(() => expect(site.stored.headline).toBe("Older!"));
});

it("shows what somebody else has saved right after the own save", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.duringSave(() => site.change({ headline: "From Ines" }));
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  expect(await screen.findByText("Ines Crane changed this page. This is the new version.")).toBeInTheDocument();
  expect(box("Headline")).toHaveValue("From Ines");
});

it("keeps a reviewer from approving what they have not seen", async () => {
  const site = serve();
  site.review(waiting);
  const user = await openAdmin("/pages/5");
  await screen.findByRole("button", { name: "Approve and publish" });
  site.change({ title: "Big news" });
  await passes(20_000);
  await notice("Ines Crane changed this page just now.");
  expect(box("Title")).toHaveValue("News");
  await user.click(screen.getByRole("button", { name: "Approve and publish" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Ines Crane changed this page" }));
  expect(site.acted).toEqual([]);
  site.change({ title: "Bigger news" });
  await passes(20_000);
  expect(await dialog.findByText(/Bigger/)).toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Show the new version" }));
  expect(box("Title")).toHaveValue("Bigger news");

  site.change({ title: "Last news" }); // not noticed yet
  await user.click(screen.getByRole("button", { name: "Approve and publish" }));
  await user.click(await screen.findByRole("button", { name: "Show the new version" }));
  expect(site.acted).toEqual([]);
  await user.click(screen.getByRole("button", { name: "Approve and publish" }));
  await waitFor(() => expect(site.acted).toEqual(["approve"]));
});

it("shows the state of the page while the fields wait for an answer", async () => {
  const site = serve();
  site.review({ ...waiting, own: true });
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  expect(screen.getByRole("button", { name: "Withdraw" })).toBeInTheDocument();
  site.change({ title: "Big news" });
  site.review(null, true);
  await passes(20_000);
  expect(await screen.findByText("Published")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Withdraw" })).not.toBeInTheDocument();
  expect(box("Headline")).toHaveValue("Older");
});

it("keeps the note for the reviewer until the page is submitted", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.change({ title: "Big news" });
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Submit/ }));
  const note = () => screen.getByRole("textbox", { name: /^Note/, hidden: true });
  await user.type(note(), "Please look");
  await user.click(screen.getByRole("button", { name: "Submit" }));
  await user.click(await screen.findByRole("button", { name: "Keep my edits" }));
  expect(site.acted).toEqual([]);
  expect(note()).toHaveValue("Please look");
  await user.click(await screen.findByRole("button", { name: "Submit" }));
  await waitFor(() => expect(site.acted).toEqual(["submit Please look"]));
  expect(site.stored).toMatchObject({ title: "Big news", headline: "Older" });
});

it("keeps the time that was chosen for Publish later until the page is scheduled", async () => {
  const site = serve();
  const user = await openAdmin("/pages/5");
  await user.type(await screen.findByRole("textbox", { name: "Headline" }), "er");
  site.change({ title: "Big news" });
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Publish later/ }));
  await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish later" }));
  await user.click(await screen.findByRole("button", { name: "Keep my edits" }));
  expect(screen.getByRole("dialog", { name: "Publish later" })).toBeInTheDocument();
});

it("takes a page offline without saving the unsaved edits", async () => {
  const site = serve();
  site.review(null, true);
  const user = await openAdmin("/pages/5");
  await user.clear(await screen.findByRole("textbox", { name: "Title" }));
  await user.click(screen.getByRole("button", { name: "Publishing actions" }));
  await user.click(await screen.findByRole("menuitem", { name: /^Unpublish/ }));
  await waitFor(() => expect(site.acted).toEqual(["unpublish"]));
  expect(site.saves).toEqual([]);
  expect(box("Title")).toHaveValue("");
});

it("leaves the blocks alone that are the same in the new version", async () => {
  const site = serve();
  site.stored.body = JSON.stringify({ items: [part("one"), { type: "raw", value: { rows: 1 } }, part("two")] });
  const user = await openAdmin("/pages/5");
  await waitFor(() => expect(words()).toEqual(["one", "two"]));
  const [, two] = screen.getAllByRole("textbox", { name: "Text" });
  await user.click(two);
  site.change({ body: JSON.stringify({ items: [part("new"), { value: { rows: 2 }, type: "raw" }, part("two"), part("one")] }) });
  await passes(20_000);
  await waitFor(() => expect(words()).toEqual(["new", "two", "one"]));
  expect(two).toHaveFocus();
  expect(JSON.parse(box("Raw JSON value").textContent!)).toEqual({ rows: 2 });
});
