import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { expect, it } from "vitest";
import { currentPath, currentSearch, openAdmin, seen } from "../../test/admin";
import { answer, superuser } from "../../test/server";

const row = (id: number, title: string, more = {}) => ({ id, title, type: "models.Article", type_label: "Article", live: true, numchild: 0, ...more });

it("a refused move keeps the dialog open, and can be tried again", async () => {
  answer("get", "/pages", { rows: [{ id: 5, title: "News", type: "models.Article", live: false, numchild: 0 }], total: 1, takes_pages: true });
  answer("post", "/pages/bulk", () => HttpResponse.error());
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Move" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Move 1 page" }));
  await user.click(await dialog.findByRole("button", { name: "Top level" }));
  await user.click(dialog.getByRole("button", { name: "Move here" }));
  expect(await screen.findByText("The server does not answer. Check your connection and try again.")).toBeInTheDocument();

  const sent = answer("post", "/pages/bulk", { results: [{ id: 5, title: "News", ok: true }] });
  await user.click(await dialog.findByRole("button", { name: "Move here" }));
  expect(await screen.findByText("1 page moved")).toBeInTheDocument();
  expect(sent[0].body).toEqual({ action: "move", ids: [5], parent: 0 });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

it("several pages are duplicated at once, and those that were refused stay ticked", async () => {
  let rows = [row(5, "News", { numchild: 3 }), row(6, "Crane")];
  answer("get", "/pages", () => ({ rows, total: rows.length }));
  const sent = answer("post", "/pages/bulk", () => {
    rows = [rows[0], row(9, "News (copy)", { live: false }), rows[1]];
    return { results: [{ id: 5, title: "News", ok: true }, { id: 6, title: "Crane", ok: false, error: "One of these is enough." }] };
  });
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select all pages of this list" }));
  expect(within(screen.getByRole("region", { name: "Selected pages" })).getAllByRole("button").map(seen)).toEqual(["Publish", "Unpublish", "Move", "Duplicate", "Delete", "Clear"]);
  await user.click(screen.getByRole("button", { name: "Duplicate" }));
  expect(await screen.findByText("1 page duplicated")).toBeInTheDocument();
  expect(await screen.findByRole("dialog", { name: "Some pages were left alone" })).toHaveTextContent("CraneOne of these is enough.");
  expect(sent.map((r) => r.body)).toEqual([{ action: "duplicate", ids: [5, 6] }]);
  await user.keyboard("{Escape}");
  expect(await screen.findByRole("link", { name: "News (copy)" })).toBeInTheDocument();
  expect(screen.getByRole("checkbox", { name: "Select Crane" })).toBeChecked();
  expect(screen.getByRole("checkbox", { name: "Select News" })).not.toBeChecked();
});

it("names a page that somebody else has deleted by its title", async () => {
  answer("get", "/pages", { rows: [row(5, "News")], total: 1 });
  answer("post", "/pages/bulk", { results: [{ id: 5, title: "", ok: false, error: "This no longer exists." }] });
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Publish" }));
  expect(await screen.findByRole("dialog", { name: "Some pages were left alone" })).toHaveTextContent("NewsThis no longer exists.");
});

it("a section shows its pages, and a search finds pages everywhere and says where they are", async () => {
  answer("get", "/pages", ({ query }) =>
    query.includes("q=ferry")
      ? { rows: [row(9, "The ferry", { location: "Home › Stories" })], total: 1 }
      : query.includes("parent_id=3")
        ? { rows: [row(7, "New crane", { url: "/new-crane", link: "https://front.test/new-crane" }), row(8, "Contact", { type_label: "Contact page", live: false, changed: { at: new Date(Date.now() - 30 * 3600e3).toISOString(), by: "Yann" } })], total: 2, takes_pages: true, crumbs: [{ label: "Pages", url: "/pages" }, { label: "Stories" }] }
        : { rows: [row(3, "Stories", { numchild: 2, takes_pages: true })], total: 1, takes_pages: false, crumbs: [{ label: "Pages" }] }
  );
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("link", { name: "2 pages" }));
  expect(await screen.findByRole("heading", { name: "Stories" })).toBeInTheDocument();
  const cells = (title: string) => within(screen.getByRole("link", { name: title }).closest("tr")!).getAllByRole("cell").map(seen);
  await screen.findByRole("link", { name: "Contact" });
  expect(cells("Contact")).toEqual(["", "Contact page", "yesterday", "Draft", ""]);
  expect(screen.getByRole("rowheader", { name: /^Contact/ })).toHaveTextContent("ContactNot on any site");
  expect(screen.getByText("yesterday")).toHaveAttribute("title", expect.stringMatching(/, by Yann$/));
  expect(screen.getByRole("link", { name: "/new-crane" })).toHaveAttribute("href", "https://front.test/new-crane");
  expect(screen.getByText("2 pages")).toBeInTheDocument();

  await user.type(screen.getByRole("searchbox"), "ferry");
  expect(await screen.findByText("Home › Stories")).toBeInTheDocument();
  expect(screen.getByText("1 page found")).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Stories" })).toBeInTheDocument();
  await user.click(screen.getByRole("link", { name: "Edit this page" }));
  await waitFor(() => expect(currentPath()).toBe("/pages/3"));
});

it("shows the drafts below a section, and its address keeps that", async () => {
  const asked = answer("get", "/pages", ({ query }) =>
    query.includes("show=waiting")
      ? { rows: [], total: 0, crumbs: [{ label: "Pages" }, { label: "Stories" }] }
      : { rows: [row(7, "New crane"), row(8, "Old crane")], total: 2, crumbs: [{ label: "Pages" }, { label: "Stories" }] }
  );
  const user = await openAdmin("/pages?section=3&page=2");
  await user.click(await screen.findByRole("button", { name: /Show/ }));
  await user.click(await screen.findByRole("option", { name: "Drafts" }));
  await waitFor(() => expect(currentSearch()).toBe("?section=3&show=drafts")); // from the first screen again
  await waitFor(() => expect(asked.at(-1)!.query).toMatch(/parent_id=3&?.*&show=drafts$/));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Change order" })).not.toBeInTheDocument());
  expect(await screen.findByText("New crane")).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: /Show/ }));
  await user.click(await screen.findByRole("option", { name: "Waiting for review" }));
  expect(await screen.findByText("Nothing waits for a review here.")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: /Show/ }));
  await user.click(await screen.findByRole("option", { name: "Default" }));
  await waitFor(() => expect(currentSearch()).toBe("?section=3"));
  expect(await screen.findByRole("button", { name: "Change order" })).toBeInTheDocument();
});

it("offers new pages only where some type fits", async () => {
  answer("get", "/pages", { rows: [row(3, "Stories", { takes_pages: true }), row(4, "Imprint")], total: 2, takes_pages: false, crumbs: [{ label: "Pages" }] });
  await openAdmin("/pages");
  expect(await screen.findByRole("link", { name: "Add a page under Stories" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Add a page under Imprint" })).not.toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "New page" })).not.toBeInTheDocument();
});

it("acts on the ticked pages that are on the screen", async () => {
  const pages = Array.from({ length: 27 }, (_, i) => row(i + 1, `Leaf ${i + 1}`, { type: i === 25 ? "models.Contact" : "models.Article" }));
  answer("get", "/pages", ({ query }) => {
    const p = new URLSearchParams(query);
    const found = p.get("q") ? pages.filter((r) => r.title === p.get("q")) : pages;
    const from = (Number(p.get("page")) - 1) * 20;
    return { rows: found.slice(from, from + 20), total: found.length, crumbs: [{ label: "Pages" }] };
  });
  const sent = answer("post", "/pages/bulk", { results: [] });
  const user = await openAdmin("/pages");
  const all = () => screen.getByRole("checkbox", { name: "Select all pages of this list" });
  await user.click(await screen.findByRole("checkbox", { name: "Select Leaf 3" }));
  expect(screen.getByText("1 selected")).toBeInTheDocument();

  await user.click(screen.getByRole("button", { name: "2" }));
  await screen.findByRole("checkbox", { name: "Select Leaf 21" });
  expect(screen.queryByText(/ selected$/)).not.toBeInTheDocument();
  expect(all()).not.toBeChecked();
  await user.click(all());
  expect(screen.getByText("7 selected")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Move" })).toBeDisabled(); // two types
  await user.click(screen.getByRole("checkbox", { name: "Select Leaf 26" }));
  expect(screen.getByRole("button", { name: "Move" })).toBeEnabled();
  await user.click(screen.getByRole("button", { name: "Delete" }));
  const question = within(await screen.findByRole("alertdialog", { name: "Delete 6 pages?" }));
  await user.click(question.getByRole("button", { name: "Delete" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(sent[0].body).toEqual({ action: "delete", ids: [21, 22, 23, 24, 25, 27] });
});

it("a move offers only the places that take the page", async () => {
  const asked = answer("get", "/pages", ({ query }) =>
    query.includes("child_type")
      ? { rows: [row(3, "Stories", { numchild: 5, takes_pages: true }), row(4, "Imprint"), row(6, "Shop", { numchild: 2 })], total: 3, takes_pages: false }
      : { rows: [row(5, "News")], total: 1, takes_pages: true }
  );
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Move" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Move 1 page" }));
  expect(await dialog.findByRole("button", { name: "Stories" })).not.toHaveAttribute("aria-disabled");
  expect(dialog.getByRole("button", { name: "Imprint" })).toHaveAttribute("title", "No Article goes below this one.");
  expect(dialog.queryByRole("button", { name: "Top level" })).not.toBeInTheDocument();
  expect(dialog.getByText("Greyed pages cannot be chosen here, but you can open them.")).toBeInTheDocument();
  await user.click(dialog.getByRole("button", { name: "Open Stories: 5 pages" }));
  await waitFor(() => expect(asked.at(-1)!.query).toContain("parent_id=3"));
  expect(asked.at(-1)!.query).toContain("exclude=5&child_type=models.Article");
});

it("does not offer to delete or move only published pages to a group that may not take them offline", async () => {
  answer("get", "/pages", { rows: [row(5, "News"), row(6, "Plans", { live: false })], total: 2, crumbs: [{ label: "Pages" }] });
  const user = await openAdmin("/pages", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit", "page:delete", "page:move"] });
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  for (const name of ["Delete", "Move"]) expect(screen.getByRole("button", { name })).toBeDisabled();
  await user.click(screen.getByRole("checkbox", { name: "Select Plans" })); // which goes, and News stays
  for (const name of ["Delete", "Move"]) expect(screen.getByRole("button", { name })).toBeEnabled();
});

it("does not promise an edit to somebody who may only look", async () => {
  answer("get", "/pages", { rows: [row(7, "New crane")], total: 1, crumbs: [{ label: "Pages", url: "/pages" }, { label: "Stories" }] });
  await openAdmin("/pages?section=3", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view"] });
  expect(await screen.findByRole("link", { name: "Open this page" })).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: "Edit this page" })).not.toBeInTheDocument();
});
