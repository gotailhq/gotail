import { screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../test/admin";
import { answer, superuser } from "../test/server";

const page = (id: number, more = {}) => ({ type: "models.Story", type_label: "Page", id, title: `Tickets ${id}`, url: `/pages/${id}`, live: true, ...more });

// search opens the box, searches for tickets, and returns it with the requests that it makes.
async function search(me: object, results: object[]) {
  answer("get", "/dashboard", {});
  const asked = answer("get", "/search", { q: "tickets", count: results.length, results });
  const user = await openAdmin("/", superuser, me);
  await user.click(await screen.findByRole("button", { name: "Search all content" }));
  const dialog = within(await screen.findByRole("dialog", { name: "Search" }));
  await user.type(dialog.getByRole("searchbox"), "tickets");
  await dialog.findByRole("listbox", { name: "Search results" });
  await waitFor(() => expect(dialog.queryByText("Searching…")).not.toBeInTheDocument());
  return { user, dialog, asked };
}

it("says nothing about sites where there is only one", async () => {
  const { dialog, asked } = await search({}, [page(1)]);
  expect(dialog.queryByRole("button", { name: /Site/ })).not.toBeInTheDocument();
  expect(dialog.getByText("Page")).toBeInTheDocument();
  expect(asked[0].query).not.toContain("site=");
});

it("finds the pages of one site, where there are several", async () => {
  const sites = [{ id: 1, name: "The Harbour Post" }, { id: 4, name: "Summer festival" }];
  const { user, dialog, asked } = await search({ sites }, [page(1, { site: "Summer festival" })]);
  expect(dialog.getByText("Page · Summer festival")).toBeInTheDocument();
  expect(asked[0].query).not.toContain("site=");
  await user.click(dialog.getByRole("button", { name: /Site/ }));
  await user.click(await screen.findByRole("option", { name: "Summer festival" }));
  await waitFor(() => expect(asked.at(-1)!.query).toContain("&site=4"));
  expect(dialog.getByRole("searchbox")).toHaveValue("tickets");
  await waitFor(() => expect(dialog.getByRole("searchbox")).toHaveFocus());
});
