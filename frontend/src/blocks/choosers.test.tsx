import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

function openPage(user = superuser) {
  const field = (name: string, kind: string, more = {}) => ({ name, label: name, kind, value: "7", ...more });
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
    crumbs: [],
    review: null,
    version: "v1",
    fields: [field("Cover", "image"), field("File", "document"), field("Next", "page"), field("Author", "snippet", { snippet_table: "authors" })],
  });
  return openAdmin("/pages/5", user);
}

it("a field says that what it refers to was deleted", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  await openPage();
  for (const what of ["image", "document", "page", "snippet"]) expect(await screen.findByText(`This ${what} was deleted`)).toBeInTheDocument();
});

it("a field does not ask for what the account may not see", async () => {
  const asked = [answer("get", "/media", {}, 403), answer("get", "/documents", {}, 403), answer("get", "/snippets/authors", {}, 403), answer("get", "/snippet-types", {}, 403)];
  answer("get", "/pages", { rows: [{ id: 7, title: "Imprint", type: "models.Page", type_label: "Page", live: true, numchild: 0 }], total: 1 });
  await openPage({ ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] });
  expect(await screen.findByText("Imprint")).toBeInTheDocument();
  expect(screen.getByText("Image #7")).toBeInTheDocument();
  expect(screen.getByText("Snippet #7")).toBeInTheDocument();
  expect(asked.flat()).toEqual([]);
});

it("the place to drop a file is in proper English", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  await openPage();
  await userEvent.click(await screen.findByRole("button", { name: "Change image" }));
  expect(await screen.findByText("Drag an image here, or choose a file")).toBeInTheDocument();
});

it("the search for a page says where each of them is", async () => {
  const about = (id: number, location: string) => ({ id, title: "About", type: "models.Page", type_label: "Page", live: true, numchild: 0, location });
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  answer("get", "/pages", ({ query }) => (query.includes("q=About") ? { rows: [about(8, "Home › Harbour"), about(9, "Home › Museum")], total: 2 } : { rows: [], total: 0 }));
  await openPage();
  await userEvent.click(await screen.findByRole("button", { name: "Change page" }));
  await userEvent.type(await screen.findByRole("searchbox", { name: "Search pages" }), "About");
  await waitFor(() => expect(screen.getAllByRole("button", { name: "About" })).toHaveLength(2));
  expect(screen.getByText("Home › Harbour")).toBeInTheDocument();
  expect(screen.getByText("Home › Museum")).toBeInTheDocument();
});
