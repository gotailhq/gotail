import { screen, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

const kinds = [
  { table: "authors", display_name: "Authors", description: "The people who write", icon: null, direct: false, count: 3 },
  { table: "films", display_name: "Films", icon: null, direct: false, count: 0 },
  { table: "prices", display_name: "Prices", icon: null, direct: true, count: 9 },
];

it("lists the kinds of snippets, but not those with an entry in the sidebar", async () => {
  answer("get", "/snippet-types", { types: kinds });
  await openAdmin("/snippets");
  const film = await screen.findByRole("link", { name: "Films" });
  expect(film).toHaveAttribute("href", "/admin/snippets/films");
  const rows = within(film.closest("table")!).getAllByRole("row").slice(1);
  expect(rows.map((row) => row.textContent)).toEqual(["AuthorsThe people who write3", "Films0"]);
  expect(within(rows[1]).getByRole("link", { name: "New entry in Films" })).toBeInTheDocument();
});

it("offers a new entry only to those who may create one", async () => {
  answer("get", "/snippet-types", { types: kinds });
  await openAdmin("/snippets", { ...superuser, is_superuser: false, permissions: ["admin:access", "snippet:view"] });
  expect(await screen.findByRole("link", { name: "Films" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /^New entry/ })).not.toBeInTheDocument();
});

it("a list of entries without a text still leads to them", async () => {
  answer("get", "/snippet-types", { types: [{ table: "tides", display_name: "Tides", icon: null, direct: true, count: 1 }] });
  answer("get", "/snippets/tides", { type_name: "Tides", headers: [], rows: [{ id: 4, cells: [] }], total: 1 });
  await openAdmin("/snippets/tides");
  expect(await screen.findByRole("link", { name: "(untitled)" })).toHaveAttribute("href", "/admin/snippets/tides/4");
});
