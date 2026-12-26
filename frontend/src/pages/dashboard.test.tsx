import { act, render, screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, signedIn, superuser } from "../../test/server";
import { App } from "../app";
import { router } from "../router";

it("shows the counts and the recently edited pages", async () => {
  answer("get", "/dashboard", {
    live_pages: 1,
    images: 0,
    documents: 3,
    edited: [{ id: 7, title: "New crane", type: "models.Article", type_label: "Article", live: true, has_unpublished_changes: true, numchild: 0, takes_pages: false, edited_by: "Ada Marsh", edited_at: new Date().toISOString() }],
  });
  await openAdmin("/");
  const page = within(await screen.findByRole("main"));
  const row = (await page.findByRole("link", { name: "New crane" })).closest("tr")!;
  expect(row).toHaveTextContent("PublishedUnpublished changes" + "Ada Marsh" + "just now");
  const cards = page.getAllByRole("link").filter((l) => !row.contains(l)).map((l) => l.textContent);
  expect(cards).toEqual(["1Published page", "0Images", "3Documents"]);
});

it("has the same labels for a page as the list", async () => {
  const row = (id: number, more: object) => ({ id, title: `Page ${id}`, type: "models.Article", type_label: "Article", live: true, has_unpublished_changes: true, numchild: 0, takes_pages: false, edited_by: "Ada Marsh", edited_at: new Date().toISOString(), ...more });
  answer("get", "/dashboard", { edited: [row(7, { review: "waiting" }), row(8, { review: "rejected" })] });
  await openAdmin("/");
  const rows = within(await screen.findByRole("table", { name: "Recently edited pages" })).getAllByRole("row").slice(1);
  expect(rows.map((r) => r.textContent)).toEqual(["Page 7PublishedWaiting for reviewAda Marshjust now", "Page 8PublishedSent backAda Marshjust now"]);
});

it("shows only what the account may see", async () => {
  answer("get", "/dashboard", { images: 1, documents: 1 });
  await openAdmin("/", { ...superuser, is_superuser: false, permissions: ["admin:access", "media:view"] });
  const page = within(await screen.findByRole("main"));
  expect(await page.findByText("Document")).toBeInTheDocument();
  expect(page.queryByText("Recently edited")).not.toBeInTheDocument();
  expect(page.queryByText(/Published page/)).not.toBeInTheDocument();
});

it("shows the project's own types where there are no pages", async () => {
  signedIn(superuser, { has_pages: false });
  answer("get", "/dashboard", { images: 2, documents: 0, edited_entries: [{ title: "Lantern", url: "/snippets/products/2", type_label: "Products", edited_by: "Ada Marsh", edited_at: new Date().toISOString() }] });
  answer("get", "/snippet-types", { types: [
    { table: "products", display_name: "Products", icon: null, direct: true, count: 3 },
    { table: "orders", display_name: "Orders", icon: null, direct: true, count: 1 },
  ] });
  await act(() => router.navigate("/"));
  render(<App />);
  const page = within(await screen.findByRole("main"));
  const row = (await page.findByRole("link", { name: "Lantern" })).closest("tr")!;
  expect(row).toHaveTextContent("LanternProductsAda Marshjust now");
  const cards = page.getAllByRole("link").filter((l) => !row.contains(l)).map((l) => l.textContent);
  expect(cards).toEqual(["3Products", "1Orders", "2Images", "0Documents"]);
  const sections = within(screen.getByRole("navigation", { name: "Admin sections" })).getAllByRole("link").map((l) => l.textContent);
  expect(sections).toEqual(["Products", "Orders", "Images", "Documents", "Users", "Settings"]);

  const { hasPerm } = (window as any).gotailAdmin;
  expect([hasPerm("page:view"), hasPerm("snippet:view")]).toEqual([false, true]);
  await act(() => router.navigate("/pages"));
  expect(await screen.findByRole("heading", { name: "Not found" })).toBeInTheDocument();
});
