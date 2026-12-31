import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { describe, expect, it } from "vitest";
import { currentPath, openAdmin, seen } from "../../test/admin";
import { answer, superuser } from "../../test/server";
import { formatDateTime } from "../format";

const inDays = (days: number) => new Date(Date.now() + days * 86_400_000).toISOString();
const ferry = { id: 11, kind: "page", kind_label: "Page", type: "models.Story", type_label: "Story", title: "The ferry", below: 2, deleted_by: "Ada Marsh", deleted_at: inDays(-2), until: inDays(28.5), may_delete: true };
const quay = { id: 12, kind: "image", kind_label: "Image", title: "Quay", deleted_at: inDays(-1), until: inDays(29.5), may_delete: true };
const kinds = [
  { value: "page", label: "Pages" },
  { value: "image", label: "Images" },
];
const trash = (...rows: object[]) => ({ rows, total: rows.length, kinds, all: 2, may_delete: 2, newest: 12 });
const withTrash = { trash_days: 30 };

describe("the trash", () => {
  it("says what is in it, and for how long", async () => {
    const asked = answer("get", "/trash", ({ query }) => (query.includes("kind=image") ? trash(quay) : trash(quay, ferry)));
    const user = await openAdmin("/trash", superuser, withTrash);
    await screen.findByText("The ferry");
    const rows = screen.getAllByRole("row").slice(1);
    expect(rows.map(seen)).toEqual(["QuayImageyesterday—29 daysRestore", "The ferrywith 2 pages below itStory2 days agoAda Marsh28 daysRestore"]);

    await user.click(screen.getByRole("button", { name: /Kind/ }));
    await user.click(await screen.findByRole("option", { name: "Images" }));
    await waitFor(() => expect(screen.queryByText("The ferry")).not.toBeInTheDocument());
    expect(asked.at(-1)!.query).toContain("kind=image");
  });

  it("brings a page back, says what is not as before, and leads there", async () => {
    answer("get", "/trash", trash(ferry));
    answer("get", "/pages/5", { error: "not here" }, 404);
    const sent = answer("post", "/trash/11/restore", { url: "/pages/5", slug: "ferry-2", is_draft: true });
    const user = await openAdmin("/trash", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: "Restore The ferry" }));
    expect(await screen.findByText("Page restored")).toBeInTheDocument();
    expect(screen.getByText("Another page has its address by now, so it ends in “ferry-2”. It is a draft, because your group may not publish pages.")).toBeInTheDocument();
    expect(sent[0].body).toEqual({});
    await user.click(screen.getByRole("button", { name: "Open" }));
    await waitFor(() => expect(currentPath()).toBe("/pages/5"));
  });

  it.each([
    [{ unscheduled: "2026-01-01T08:00:00Z" }, `It no longer goes live on ${formatDateTime("2026-01-01T08:00:00Z")}, because that time is over.`],
    [{ missed_below: 1 }, "1 page below it no longer goes live, because its time is over."],
    [{ missed_below: 2 }, "2 pages below it no longer go live, because their time is over."],
    [{ draft_slug: "election-2" }, "Another page has the address of its draft by now, so that one ends in “election-2”."],
  ])("says what else is not as before: %#", async (more, text) => {
    answer("get", "/trash", trash(ferry));
    answer("post", "/trash/11/restore", { url: "/pages/5", missed_below: 0, ...more });
    const user = await openAdmin("/trash", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: "Restore The ferry" }));
    expect(await screen.findByText(text)).toBeInTheDocument();
  });

  it("asks for a new place when the page above is gone", async () => {
    answer("get", "/trash", trash(ferry));
    const asked = answer("get", "/pages", { rows: [{ id: 3, title: "News", type: "models.Story", type_label: "Story", live: true, numchild: 0, takes_pages: true }], total: 1, takes_pages: false });
    const sent = answer("post", "/trash/11/restore", ({ body }) =>
      body.parent === undefined ? HttpResponse.json({ error: "The page above it is not there any more.", fields: ["parent"] }, { status: 400 }) : { url: "/pages/5" }
    );
    const user = await openAdmin("/trash", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: "Restore The ferry" }));
    const dialog = within(await screen.findByRole("dialog", { name: "Where should “The ferry” go?" }));
    await user.click(await dialog.findByRole("button", { name: "News" }));
    expect(asked.at(-1)!.query).toContain("child_type=models.Story");
    await user.click(dialog.getByRole("button", { name: "Restore here" }));
    expect(await screen.findByText("Page restored")).toBeInTheDocument();
    expect(sent.at(-1)!.body).toEqual({ parent: 3 });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("is emptied up to what is on the screen, after a question", async () => {
    let isEmpty = false;
    answer("get", "/trash", () => (isEmpty ? { ...trash(), all: 0, may_delete: 0 } : trash(ferry)));
    const sent = answer("post", "/trash/empty", () => ((isEmpty = true), { deleted: 2 }));
    const user = await openAdmin("/trash?kind=page", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: "Empty trash bin" }));
    const question = within(await screen.findByRole("alertdialog", { name: "Empty the trash bin?" }));
    expect(question.getByText("Both items will be deleted for good, also those that you don't see right now. You can't undo this.")).toBeInTheDocument();
    await user.click(question.getByRole("button", { name: "Empty trash bin" }));
    expect(await screen.findByText("2 items deleted for good")).toBeInTheDocument();
    expect(sent[0].body).toEqual({ newest: 12 });
    expect(await screen.findByText("The trash bin is empty")).toBeInTheDocument();
    expect(screen.getByText("Deleted pages and images will show up here.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Empty trash bin" })).not.toBeInTheDocument();
  });

  it("keeps what was online for somebody who may not take pages offline", async () => {
    answer("get", "/trash", { ...trash({ ...ferry, may_delete: false }, quay), may_delete: 1 });
    const user = await openAdmin("/trash", superuser, withTrash);
    const row = await screen.findByRole("row", { name: /The ferry/ });
    expect(within(row).queryByRole("button", { name: /^Delete for good/ })).not.toBeInTheDocument();
    expect(within(screen.getByRole("row", { name: /Quay/ })).getByRole("button", { name: /^Delete for good: / })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Empty trash bin" }));
    expect(await screen.findByText("1 of the 2 items will be deleted for good. The other one was published, and your group may not take pages offline. You can't undo this.")).toBeInTheDocument();
  });

  it.each([
    [ferry, "Its history and the 2 pages below it will be deleted too. You can't undo this."],
    [{ ...ferry, below: 1 }, "Its history and the page below it will be deleted too. You can't undo this."],
    [{ ...ferry, below: 0 }, "Its history will be deleted too. You can't undo this."],
    [quay, "You can't undo this."],
  ])("asks before something is deleted for good: %#", async (row, text) => {
    answer("get", "/trash", trash(row));
    const user = await openAdmin("/trash", superuser, withTrash);
    await user.click(await screen.findByRole("button", { name: /^Delete for good/ }));
    expect(await screen.findByRole("alertdialog", { name: `Delete “${row.title}” for good?` })).toHaveAccessibleDescription(text);
  });

  it("is called a trash bin also when it does not load", async () => {
    answer("get", "/trash", () => HttpResponse.error());
    await openAdmin("/trash", superuser, withTrash);
    expect(await screen.findByText(/^The server does not answer/)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Trash bin" })).toBeInTheDocument();
  });

  it("is not there when it is switched off", async () => {
    await openAdmin("/trash", superuser, { trash_days: 0 });
    expect(await screen.findByText("We could not find this page")).toBeInTheDocument();
  });

  it("is not for somebody who may delete nothing", async () => {
    await openAdmin("/trash", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view"] }, withTrash);
    expect(await screen.findByText("You do not have access to this section")).toBeInTheDocument();
  });
});

describe("a deletion", () => {
  const documents = { documents: [{ id: 7, title: "Menu", size: 5, mime: "text/plain", file_url: "/media/menu.txt" }], total: 1 };
  const ask = async (more: object) => {
    answer("get", "/documents", documents);
    const user = await openAdmin("/documents", superuser, more);
    await user.click(await screen.findByRole("button", { name: /^Delete/ }));
    return { user, question: await screen.findByRole("alertdialog") };
  };

  it.each([
    [{ trash_days: 30 }, "You can restore it from the trash bin."],
    [{ trash_days: -1 }, "You can restore it from the trash bin."], // until somebody empties it
    [{ trash_days: 0 }, "You can't undo this."],
  ])("with %o says what is true", async (more, text) => {
    const { question } = await ask(more);
    expect(question).toHaveAccessibleName("Delete “Menu”?");
    expect(question).toHaveAccessibleDescription(`Links to it will stop working. ${text}`);
  });

  it("can be undone", async () => {
    answer("delete", "/documents/7", { trashed: 12 });
    const sent = answer("post", "/trash/12/restore", { url: "/documents/7" });
    const { user, question } = await ask(withTrash);
    await user.click(within(question).getByRole("button", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Undo" }));
    expect(await screen.findByText("It is back")).toBeInTheDocument();
    expect(sent).toHaveLength(1);
    await waitFor(() => expect(screen.queryByText("Document deleted")).not.toBeInTheDocument());
  });

  it("leads to the trash bin when it needs a new place", async () => {
    answer("delete", "/documents/7", { trashed: 11 });
    answer("post", "/trash/11/restore", { error: "The page above it was deleted as well. Restore its section first if that is still in the trash bin, or choose a new place.", fields: ["parent"] }, 400);
    answer("get", "/trash", trash(ferry));
    const { user, question } = await ask(withTrash);
    await user.click(within(question).getByRole("button", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Undo" }));
    expect(await screen.findByText("The page above it was deleted as well. Restore its section first if that is still in the trash bin, or choose a new place.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Open" }));
    expect(await screen.findByRole("button", { name: "Restore The ferry" })).toBeInTheDocument();
    expect(currentPath()).toBe("/trash");
  });

  it("offers no undo without a trash", async () => {
    answer("delete", "/documents/7", () => new Response(null, { status: 204 }));
    const { user, question } = await ask({ trash_days: 0 });
    await user.click(within(question).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Document deleted")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Trash bin" })).not.toBeInTheDocument();
  });

  describe("of several pages", () => {
    // undo deletes Below, Above and Beside, and answers with the order in which they come back.
    const undo = async (restored: Record<number, object>) => {
      const row = (id: number, title: string) => ({ id, title, type: "models.Story", type_label: "Story", live: false, numchild: 0 });
      const titles = ["Below", "Above", "Beside"];
      answer("get", "/pages", { rows: titles.map((title, i) => row(i + 5, title)), total: 3, crumbs: [{ label: "Pages" }] });
      answer("post", "/pages/bulk", { results: titles.map((title, i) => ({ id: i + 5, title, ok: true, trashed: i + 21 })) });
      const order: number[] = [];
      for (const id of [21, 22, 23]) answer("post", `/trash/${id}/restore`, () => (order.push(id), restored[id] ?? { url: "/pages/1" }));
      const user = await openAdmin("/pages", superuser, withTrash);
      await user.click(await screen.findByRole("checkbox", { name: "Select all pages of this list" }));
      await user.click(screen.getByRole("button", { name: /^Delete/ }));
      const question = await screen.findByRole("alertdialog", { name: "Delete 3 pages?" });
      expect(question).toHaveAccessibleDescription("You can restore them from the trash bin.");
      await user.click(within(question).getByRole("button", { name: "Delete" }));
      await user.click(await screen.findByRole("button", { name: "Undo" }));
      return order;
    };
    const gone = (error: string) => HttpResponse.json({ error }, { status: 404 });

    it("is undone from the last to the first", async () => {
      const order = await undo({});
      expect(await screen.findByText("They are back")).toBeInTheDocument();
      expect(order).toEqual([23, 22, 21]);
    });

    it.each([
      [
        { 22: gone("This is not in the trash bin any more.") },
        "2 of 3 came back",
        "“Above”: This is not in the trash bin any more.",
      ],
      [
        { 21: gone("Gone."), 22: gone("Gone."), 23: gone("Gone.") },
        "None of 3 came back",
        "“Beside”, “Above”, and “Below”: Gone.",
      ],
      [
        { 21: { url: "/pages/5", slug: "below-2" }, 22: { url: "/pages/6", is_draft: true }, 23: { url: "/pages/7", is_draft: true } },
        "They are back",
        "1 address had to change, because another page has the old one by now: “below-2”. 2 pages are drafts, because your group may not publish pages.",
      ],
      [
        { 21: { url: "/pages/5", unscheduled: "2026-01-01T08:00:00Z", missed_below: 1 }, 22: { url: "/pages/6", unscheduled: "2026-01-01T08:00:00Z" } },
        "They are back",
        "3 pages no longer go live, because their time is over.",
      ],
      [
        { 21: { url: "/pages/5", slug: "below-2" }, 22: { url: "/pages/6", draft_slug: "above-2" }, 23: gone("Gone.") },
        "2 of 3 came back",
        "2 addresses had to change, because other pages have the old ones by now: “above-2” and “below-2”. “Beside”: Gone.",
      ],
    ])("says what is not as before: %#", async (restored, text, news) => {
      const order = await undo(restored);
      expect(await screen.findByText(text)).toBeInTheDocument();
      expect(screen.getByText(news)).toBeInTheDocument();
      expect(order).toHaveLength(3);
    });
  });
});
