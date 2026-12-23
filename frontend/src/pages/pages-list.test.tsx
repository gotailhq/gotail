import { screen, waitFor, within } from "@testing-library/react";
import { HttpResponse } from "msw";
import { expect, it } from "vitest";
import { currentPath, openAdmin } from "../../test/admin";
import { answer } from "../../test/server";

const row = (id: number, title: string, more = {}) => ({ id, title, type: "models.Article", type_label: "Article", live: true, numchild: 0, ...more });

it("a refused move keeps the dialog open, and can be tried again", async () => {
  answer("get", "/pages", { rows: [{ id: 5, title: "News", type: "models.Article", live: false, numchild: 0 }], total: 1 });
  answer("post", "/pages/bulk", () => HttpResponse.error());
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("checkbox", { name: "Select News" }));
  await user.click(screen.getByRole("button", { name: "Move" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Move 1 page" }));
  await user.click(await dialog.findByRole("button", { name: "Top level" }));
  await user.click(dialog.getByRole("button", { name: "Move here" }));
  expect(await screen.findByText("The action failed")).toBeInTheDocument();

  const sent = answer("post", "/pages/bulk", { results: [{ id: 5, title: "News", ok: true }] });
  await user.click(await dialog.findByRole("button", { name: "Move here" }));
  expect(await screen.findByText("1 page moved")).toBeInTheDocument();
  expect(sent[0].body).toEqual({ action: "move", ids: [5], parent: 0 });
  await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
});

it("a section shows its pages, and a search finds pages everywhere and says where they are", async () => {
  answer("get", "/pages", ({ query }) =>
    query.includes("q=ferry")
      ? { rows: [row(9, "The ferry", { location: "Home › Stories" })], total: 1 }
      : query.includes("parent_id=3")
        ? { rows: [row(7, "New crane"), row(8, "Contact", { type_label: "Contact page", live: false })], total: 2, takes_pages: true, crumbs: [{ label: "Pages", url: "/pages" }, { label: "Stories" }] }
        : { rows: [row(3, "Stories", { numchild: 2, takes_pages: true })], total: 1, takes_pages: false, crumbs: [{ label: "Pages" }] }
  );
  const user = await openAdmin("/pages");
  await user.click(await screen.findByRole("link", { name: "2 pages" }));
  expect(await screen.findByRole("heading", { name: "Stories" })).toBeInTheDocument();
  const cells = (title: string) => within(screen.getByRole("link", { name: title }).closest("tr")!).getAllByRole("gridcell").map((c) => c.textContent);
  await screen.findByRole("link", { name: "Contact" });
  expect(cells("Contact")).toEqual(["", "Contact page", "Not on any site", "Draft", ""]);
  expect(screen.getByText("2 pages")).toBeInTheDocument();

  await user.type(screen.getByRole("searchbox"), "ferry");
  expect(await screen.findByText("Home › Stories")).toBeInTheDocument();
  expect(screen.getByText("1 page found")).toBeInTheDocument();
  expect(screen.getByRole("heading", { name: "Stories" })).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Edit this page" }));
  await waitFor(() => expect(currentPath()).toBe("/pages/3"));
});

it("offers new pages only where some type fits", async () => {
  answer("get", "/pages", { rows: [row(3, "Stories", { takes_pages: true }), row(4, "Imprint")], total: 2, takes_pages: false, crumbs: [{ label: "Pages" }] });
  await openAdmin("/pages");
  expect(await screen.findByRole("button", { name: "Add a page under Stories" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Add a page under Imprint" })).not.toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "New page" })).not.toBeInTheDocument();
});
