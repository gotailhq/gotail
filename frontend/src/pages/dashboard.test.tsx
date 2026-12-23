import { screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

it("shows the counts, the recently edited pages and the snippets", async () => {
  answer("get", "/dashboard", {
    live_pages: 1,
    images: 0,
    documents: 3,
    edited: [{ id: 7, title: "New crane", type: "models.Article", type_label: "Article", live: true, has_unpublished_changes: true, numchild: 0, takes_pages: false, edited_by: "Ada Marsh", edited_at: new Date().toISOString() }],
  });
  answer("get", "/snippet-types", { types: [{ table: "authors", display_name: "Authors", icon: null, direct: false, count: 1 }, { table: "movies", display_name: "Movies", icon: null, direct: true, count: 9 }] });
  await openAdmin("/");
  const page = within(await screen.findByRole("main"));
  const row = (await page.findByRole("link", { name: "New crane" })).closest("tr")!;
  expect(row).toHaveTextContent("PublishedUnpublished changes" + "Ada Marsh" + "just now");
  const cards = page.getAllByRole("link").filter((l) => !row.contains(l)).map((l) => l.textContent);
  expect(cards).toEqual(["1Published page", "0Images", "3Documents", "Authors1 entry"]);
});

it("asks only for what the account may see", async () => {
  const asked = answer("get", "/snippet-types", { types: [] });
  answer("get", "/dashboard", { images: 1, documents: 1 });
  await openAdmin("/", { ...superuser, is_superuser: false, permissions: ["admin:access", "media:view"] });
  const page = within(await screen.findByRole("main"));
  expect(await page.findByText("Document")).toBeInTheDocument();
  expect(page.queryByText("Recently edited")).not.toBeInTheDocument();
  expect(page.queryByText(/Published page/)).not.toBeInTheDocument();
  expect(asked.filter((r) => r.query.includes("counts"))).toEqual([]);
});
