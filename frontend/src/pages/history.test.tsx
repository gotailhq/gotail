import { screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

const version = (id: number, more = {}) => ({ id, created_by: "Ada Marsh", created_at: `2026-12-${id}T09:00:00Z`, status: "draft", comment: "Draft saved", ...more });
const crumbs = [{ label: "Pages", url: "/pages" }, { label: "News", url: "/pages/5" }];

function serve(more = {}) {
  const rows = [version(14), version(13, { status: "published" }), version(12, { status: "published", comment: "Created" })];
  answer("get", "/pages/5/revisions", { title: "News", crumbs, published_id: 13, rows, total: rows.length, page: 1, per_page: 20, ...more });
  return answer("get", "/pages/5/revisions/diff", ({ query }) => ({
    changes: query.includes("from=12") ? [] : [
      { label: "Title", status: "changed", old: "The first ferry", new: "The last ferry" },
      { label: "Body › Quote", status: "removed", old: "Nobody waits" },
      { label: "Body › Text", status: "changed", old: "Same", new: "Same" },
      { label: "Body › Line", status: "added" },
      { label: "Body", status: "reordered" },
    ],
  }));
}

const rowOf = (day: number) => within(screen.getByText(new RegExp(`Dec ${day}, 2026`)).closest("tr")!);

it("says which version is current and which one is on the site, and what a save changed", async () => {
  const asked = serve();
  const user = await openAdmin("/pages/5/revisions");
  expect(await screen.findByText("Every save of “News” is kept. See what a save changed, or bring a version back.")).toBeInTheDocument();
  expect(rowOf(14).getByText("Current")).toBeInTheDocument();
  expect(rowOf(13).getByText("Published")).toBeInTheDocument();
  expect(rowOf(12).getByText("Earlier")).toBeInTheDocument();
  expect(rowOf(14).queryByRole("button", { name: /^Restore: version/ })).not.toBeInTheDocument();
  expect(rowOf(12).queryByRole("button", { name: /^Changes: version/ })).not.toBeInTheDocument();

  await user.click(rowOf(14).getByRole("button", { name: /^Changes: version/ }));
  const list = within(await screen.findByRole("list", { name: "Changes" }));
  expect(list.getAllByRole("listitem").map((c) => c.textContent)).toEqual([
    "TitleThe  removed: first added: last unchanged:  ferry",
    "Body › QuoteRemovedNobody waits",
    "Body › TextThe text is the same. Its formatting or an option has changed.",
    "Body › LineAddedIt has no text.",
    "BodyThe blocks are in another order.",
  ]);
  expect(list.getByText("first").tagName).toBe("DEL");
  expect(list.getByText("last").tagName).toBe("INS");
  expect(asked.map((r) => r.query)).toEqual(["?from=previous&to=14"]);
});

it("keeps what a reviewer has decided when their account is gone", async () => {
  serve();
  const day = (d: number) => `2026-12-${d}T09:00:00Z`;
  answer("get", "/pages/5/reviews", {
    reviews: [
      { status: "waiting", submitted_by: "Yann", submitted_at: day(14), own: false },
      { status: "approved", submitted_by: "Yann", submitted_at: day(13), decided_at: day(13), own: false },
      { status: "withdrawn", submitted_by: "", submitted_at: day(12), decided_at: day(12), comment: "Name the source.", own: false },
    ],
  });
  await openAdmin("/pages/5/revisions");
  const story = within(await screen.findByRole("list", { name: "Reviews" })).getAllByRole("listitem");
  expect(story).toHaveLength(3);
  expect(story[0]).not.toHaveTextContent("Somebody");
  expect(story[1]).toHaveTextContent(/^Yann asked for a review.*Somebody approved it/);
  expect(story[2]).toHaveTextContent(/^Somebody asked for a review.*Somebody sent it back.*“Name the source.”/);
});

it("says how many versions it keeps, and compares the last one of a page with the one on the next", async () => {
  serve({ total: 50, per_page: 3, limit: 50 });
  await openAdmin("/pages/5/revisions");
  expect(await screen.findByText(/^The last 50 saves of “News” are kept\./)).toBeInTheDocument();
  expect(rowOf(12).getByRole("button", { name: /^Changes: version/ })).toBeInTheDocument();
});

it("does not compare the last save that is kept with the published version", async () => {
  serve({ limit: 2 });
  await openAdmin("/pages/5/revisions");
  await screen.findByText("Current");
  expect([14, 13, 12].map((day) => !!rowOf(day).queryByRole("button", { name: /^Changes: version/ }))).toEqual([true, false, false]);
});

it("compares two ticked versions, the older one first", async () => {
  const asked = serve();
  const user = await openAdmin("/pages/5/revisions");
  for (const day of [14, 12]) await user.click(await screen.findByRole("checkbox", { name: new RegExp(`Dec ${day}, 2026`) }));
  expect(rowOf(13).getByRole("checkbox")).toBeDisabled();
  await user.click(screen.getByRole("button", { name: "Compare" }));
  expect(await screen.findByText("The two versions are the same.")).toBeInTheDocument();
  expect(asked.map((r) => r.query)).toEqual(["?from=12&to=14"]);
});

it("shows what a restore changes before it does it, and opens the page after it", async () => {
  const asked = serve();
  const sent = answer("post", "/pages/5/revisions/13/restore", {});
  answer("get", "/pages/5", { page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: true, numchild: 0 }, crumbs, fields: [] });
  const user = await openAdmin("/pages/5/revisions");
  await screen.findByText("Current");
  await user.click(rowOf(13).getByRole("button", { name: /^Restore: version/ }));
  const dialog = within(await screen.findByRole("dialog", { name: /^Restore the version of Dec 13, 2026/ }));
  await dialog.findByRole("list", { name: "Changes" });
  expect(asked.map((r) => r.query)).toEqual(["?from=current&to=13"]);
  expect(sent).toHaveLength(0);
  await user.click(dialog.getByRole("button", { name: "Restore this version" }));
  await waitFor(() => expect(currentPath()).toBe("/pages/5"));
  expect(sent).toHaveLength(1);
  expect(screen.getByText("Version restored as the draft")).toBeInTheDocument();
});

it("says that the page keeps its slug when another page has the old one", async () => {
  serve();
  answer("post", "/pages/5/revisions/13/restore", { kept_slug: "news-2" });
  answer("get", "/pages/5", { page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: true, numchild: 0 }, crumbs, fields: [] });
  const user = await openAdmin("/pages/5/revisions");
  await screen.findByText("Current");
  await user.click(rowOf(13).getByRole("button", { name: /^Restore: version/ }));
  await user.click(await screen.findByRole("button", { name: "Restore this version" }));
  expect(await screen.findByText("The page keeps the slug “news-2”, because another page has the old one by now.")).toBeInTheDocument();
});

it("cuts a long unchanged text between two words", async () => {
  serve();
  const long = "Zwölf Boxkämpfer 👨‍👩‍👧 jagen Viktor ".repeat(40);
  answer("get", "/pages/5/revisions/diff", { changes: [{ label: "Body", status: "changed", old: `${long}old`, new: `${long}new` }] });
  const user = await openAdmin("/pages/5/revisions");
  await screen.findByText("Current");
  await user.click(rowOf(14).getByRole("button", { name: /^Changes: version/ }));
  const list = await screen.findByRole("list", { name: "Changes" });
  expect(list).toHaveTextContent("removed: old added: new"); // for people who do not see the colours
  const text = [...list.querySelectorAll("p > :not(.sr-only)")].map((part) => part.textContent).join("");
  expect(text.length).toBeLessThan(300);
  for (const word of text.replace(/^Body/, "").trim().split(/\s+/)) expect(["…", "Zwölf", "Boxkämpfer", "👨‍👩‍👧", "jagen", "Viktor", "oldnew"]).toContain(word);
});

it("does not show an old comparison while a new one loads", async () => {
  serve();
  let text = "Frist draft";
  let wait = Promise.resolve();
  answer("get", "/pages/5/revisions/diff", async () => (await wait, Response.json({ changes: [{ label: "Title", status: "added", new: text }] })));
  const user = await openAdmin("/pages/5/revisions");
  await screen.findByText("Current");
  const open = () => user.click(rowOf(14).getByRole("button", { name: /^Changes: version/ }));
  await open();
  await screen.findByText("Frist draft");
  await user.click(screen.getAllByRole("button", { name: "Close" })[0]);
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  let go = () => {};
  wait = new Promise<void>((done) => (go = done));
  text = "First draft";
  await open();
  await screen.findByRole("dialog");
  expect(screen.queryByText("Frist draft")).not.toBeInTheDocument();
  go();
  expect(await screen.findByText("First draft")).toBeInTheDocument();
});

it("only compares for somebody who may not edit", async () => {
  serve();
  await openAdmin("/pages/5/revisions", { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view"] });
  expect(await screen.findAllByRole("button", { name: /^Compare with current: version/ })).toHaveLength(2);
  expect(screen.queryByRole("button", { name: /^Restore: version/ })).not.toBeInTheDocument();
});
