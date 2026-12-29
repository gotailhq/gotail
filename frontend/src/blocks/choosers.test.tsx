import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

afterEach(() => void vi.unstubAllGlobals());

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
  answer("get", "/media", { error: "This image no longer exists." }, 404);
  answer("get", "/documents", { error: "This document no longer exists." }, 404);
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  await openPage();
  for (const what of ["image", "document", "page", "snippet"]) expect(await screen.findByText(`This ${what} was deleted`)).toBeInTheDocument();
});

it("what a field refers to opens in a new tab, if it is still there", async () => {
  answer("get", "/media", { images: [{ id: 7, title: "Quay", file_url: "/media/images/original/quay.jpg", width: 4, height: 3 }], total: 1 });
  answer("get", "/documents", { error: "This document no longer exists." }, 404);
  answer("get", "/pages", { rows: [{ id: 7, title: "Imprint", type: "models.Page", type_label: "Page", live: true, numchild: 0 }], total: 1 });
  answer("get", "/snippets/authors", { rows: [{ id: 7, cells: ["Ada"] }], total: 1 });
  await openPage();
  for (const [what, where] of [["image", "/media/7"], ["page", "/pages/7"], ["snippet", "/snippets/authors/7"]]) {
    const link = await screen.findByRole("link", { name: `View ${what} in a new tab` });
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("href")).toMatch(new RegExp(`${where}$`));
  }
  expect(await screen.findByText("This document was deleted")).toBeInTheDocument();
  expect(screen.queryByRole("link", { name: /^View document/ })).not.toBeInTheDocument();
});

it("a field does not ask for what the account may not see, and offers no other one", async () => {
  const asked = [answer("get", "/media", {}, 403), answer("get", "/documents", {}, 403), answer("get", "/snippets/authors", {}, 403), answer("get", "/snippet-types", {}, 403)];
  answer("get", "/pages", { rows: [{ id: 7, title: "Imprint", type: "models.Page", type_label: "Page", live: true, numchild: 0 }], total: 1 });
  await openPage({ ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] });
  expect(await screen.findByText("Imprint")).toBeInTheDocument();
  expect(screen.getByText("Image #7")).toBeInTheDocument();
  expect(screen.getByText("Snippet #7")).toBeInTheDocument();
  expect(asked.flat()).toEqual([]);
  expect(screen.getAllByRole("link", { name: /in a new tab$/ })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "Change page" })).toBeEnabled();
  for (const what of ["image", "document", "snippet"]) {
    expect(screen.getByRole("button", { name: `Change ${what}` })).toBeDisabled();
    expect(screen.getByText(`Your group may not see ${what}s.`)).toBeInTheDocument();
  }
});

it("the place to drop a file is in proper English", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  await openPage();
  await userEvent.click(await screen.findByRole("button", { name: "Change image" }));
  expect(await screen.findByText("Drag an image here, or")).toBeInTheDocument();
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

it("an entry is called by its first column, and the others stand below it in the list", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [{ id: 7, cells: ["Ada", "", "Harbour desk", "Yes"] }], total: 1 });
  await openPage();
  expect(await screen.findByText("Ada")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Change snippet" }));
  expect(within(await screen.findByRole("dialog")).getByText("Ada")).toBeInTheDocument();
  expect(screen.getByText("Harbour desk · Yes")).toBeInTheDocument();
});

it("a search that finds nothing does not say that there is nothing at all", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", ({ query }) => (query.includes("q=x") ? { rows: [], total: 0 } : { rows: [{ id: 7, cells: ["Ada"] }], total: 1 }));
  await openPage();
  await userEvent.click(await screen.findByRole("button", { name: "Change snippet" }));
  await userEvent.type(await screen.findByRole("searchbox", { name: "Search snippets" }), "x");
  expect(await screen.findByText("No snippets match “x”.")).toBeInTheDocument();
  expect(screen.queryByText("No snippets of this type yet.")).not.toBeInTheDocument();
});

it("the same file can be chosen again after an upload, and after a refusal", async () => {
  let refused = false;
  const real = window.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) => {
    if (!(init?.body instanceof FormData)) return real(url, init);
    return refused ? Response.json({ error: "Not an image." }, { status: 400 }) : Response.json({ image: { id: 3, file_url: "/media/images/original/quay.png" } });
  });
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  const user = await openPage();
  await user.click(await screen.findByRole("button", { name: "Change image" }));
  const input = (await screen.findByRole("dialog")).querySelector<HTMLInputElement>("input[type=file]")!;
  const quay = new File(["x"], "quay.png", { type: "image/png" });
  await user.upload(input, quay);
  await user.click(await screen.findByRole("button", { name: "Upload" }));
  await waitFor(() => expect(screen.queryByRole("button", { name: "Upload" })).not.toBeInTheDocument());
  refused = true;
  await user.upload(input, quay);
  await user.click(await screen.findByRole("button", { name: "Upload" }));
  expect(await screen.findByRole("alert")).toHaveTextContent("Not an image.");
  await user.upload(input, quay);
  expect(screen.queryByRole("alert")).not.toBeInTheDocument();
});

it("a field says which types it takes, and its list has no others", async () => {
  const asked = answer("get", "/media", { images: [], total: 0 });
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
    crumbs: [],
    review: null,
    version: "v1",
    fields: [{ name: "logo", label: "Logo", kind: "image", formats: ["svg", "png", "webp"] }],
  });
  const user = await openAdmin("/pages/5", superuser);
  await user.click(await screen.findByRole("button", { name: "Choose image" }));
  expect(await screen.findByText("SVG, PNG or WebP")).toBeInTheDocument();
  expect(await screen.findByText("Only SVG, PNG or WebP can be chosen here.")).toBeInTheDocument();
  expect(new URLSearchParams(asked.at(-1)!.query).get("formats")).toBe("svg,png,webp");
});

it("a file that is something else than its name says is not chosen for a field that takes only some formats", async () => {
  const real = window.fetch;
  vi.stubGlobal("fetch", async (url: string, init?: RequestInit) =>
    init?.body instanceof FormData ? Response.json({ image: { id: 3, title: "quay", file_url: "/media/images/original/quay.png" } }) : real(url, init),
  );
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
    crumbs: [],
    review: null,
    version: "v1",
    fields: [{ name: "body", label: "Body", kind: "stream", value: '{"items":[{"type":"photo","value":0}]}', allowed_blocks: [{ type: "photo", label: "Photo", kind: "image_chooser", image_types: ["jpeg", "webp"] }] }],
  });
  await openAdmin("/pages/5", superuser);
  const user = userEvent.setup({ applyAccept: false });
  await user.click(await screen.findByRole("button", { name: "Choose image" }));
  await user.upload((await screen.findByText("choose a file")).querySelector("input")!, new File(["a"], "quay.png"));
  expect(await screen.findByText("quay.png is not one of the types this field accepts (JPEG or WebP).")).toBeInTheDocument();
  await user.upload((await screen.findByText("choose a file")).querySelector("input")!, new File(["a"], "quay.jpg"));
  await user.click(await screen.findByRole("button", { name: "Upload" }));
  expect(await screen.findByText("quay.jpg is really a PNG. It is in the library now, but this field accepts only JPEG or WebP.")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Select image" })).toBeDisabled();
  await user.keyboard("{Escape}"); // nobody has typed anything
  await waitFor(() => expect(screen.queryByRole("dialog", { hidden: true })).not.toBeInTheDocument());
});
