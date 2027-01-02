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
  for (const what of ["image", "document", "page", "entry"]) expect(await screen.findByText(`This ${what} was deleted`)).toBeInTheDocument();
});

it("what a field refers to opens in a new tab, if it is still there", async () => {
  answer("get", "/media", { images: [{ id: 7, title: "Quay", file_url: "/media/images/original/quay.jpg", width: 4, height: 3 }], total: 1 });
  answer("get", "/documents", { error: "This document no longer exists." }, 404);
  answer("get", "/pages", { rows: [{ id: 7, title: "Imprint", type: "models.Page", type_label: "Page", live: true, numchild: 0 }], total: 1 });
  answer("get", "/snippets/authors", { rows: [{ id: 7, cells: ["Ada"] }], total: 1 });
  await openPage();
  for (const [what, where] of [["image", "/media/7"], ["page", "/pages/7"], ["entry", "/snippets/authors/7"]]) {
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
  expect(screen.getByText("Entry #7")).toBeInTheDocument();
  expect(asked.flat()).toEqual([]);
  expect(screen.getAllByRole("link", { name: /in a new tab$/ })).toHaveLength(1);
  expect(screen.getByRole("button", { name: "Change page" })).toBeEnabled();
  for (const [what, all] of [["image", "images"], ["document", "documents"], ["entry", "entries"]]) {
    expect(screen.getByRole("button", { name: `Change ${what}` })).toBeDisabled();
    expect(screen.getByText(`Your group may not see ${all}.`)).toBeInTheDocument();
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
  await userEvent.click(screen.getByRole("button", { name: "Change entry" }));
  expect(within(await screen.findByRole("dialog")).getByText("Ada")).toBeInTheDocument();
  expect(screen.getByText("Harbour desk · Yes")).toBeInTheDocument();
});

it("an entry with a name of its own has all of its columns below it", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", { rows: [{ id: 7, name: "Ada Lovelace", cells: ["Ada", "Harbour desk"] }], total: 1 });
  await openPage();
  expect(await screen.findByText("Ada Lovelace")).toBeInTheDocument();
  await userEvent.click(screen.getByRole("button", { name: "Change entry" }));
  expect(within(await screen.findByRole("dialog")).getByText("Ada Lovelace")).toBeInTheDocument();
  expect(screen.getByText("Ada · Harbour desk")).toBeInTheDocument();
});

it("a search that finds nothing does not say that there is nothing at all", async () => {
  answer("get", "/media", { images: [], total: 0 });
  answer("get", "/documents", { documents: [], total: 0 });
  answer("get", "/pages", { rows: [], total: 0 });
  answer("get", "/snippets/authors", ({ query }) => (query.includes("q=x") ? { rows: [], total: 0 } : { rows: [{ id: 7, cells: ["Ada"] }], total: 1 }));
  await openPage();
  await userEvent.click(await screen.findByRole("button", { name: "Change entry" }));
  await userEvent.type(await screen.findByRole("searchbox", { name: "Search entries" }), "x");
  expect(await screen.findByText("No entries match “x”.")).toBeInTheDocument();
  expect(screen.queryByText("No entries yet.")).not.toBeInTheDocument();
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

// openNews is a page in a section, with a draft and another page beside it.
function openNews(...fields: object[]) {
  const row = (id: number, title: string, live: boolean) => ({ id, title, type: "models.Page", type_label: "Page", live, numchild: 0 });
  const asked = answer("get", "/pages", { rows: [row(5, "News", true), row(8, "Imprint", true), row(9, "Plans", false)], total: 3 });
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: true, numchild: 0 },
    crumbs: [{ label: "Pages", url: "/pages" }, { label: "Home", url: "/pages?section=2" }, { label: "Harbour", url: "/pages?section=3" }, { label: "News", url: "/pages?section=5" }],
    review: null,
    version: "v1",
    fields,
  });
  return { asked, admin: openAdmin("/pages/5", superuser) };
}

it("a block for a page opens in the section of the edited page, and takes only what is online", async () => {
  const { asked, admin } = openNews({ name: "body", label: "Body", kind: "stream", value: '{"items":[{"type":"next","value":0}]}', allowed_blocks: [{ type: "next", label: "Next", kind: "page_chooser" }] });
  const user = await admin;
  await user.click(await screen.findByRole("button", { name: "Choose page" }));
  expect(await screen.findByRole("button", { name: "Imprint" })).not.toHaveAttribute("aria-disabled");
  expect(screen.getByRole("button", { name: "Plans" })).toHaveAttribute("title", "Only published pages can be chosen here.");
  expect(screen.getByRole("button", { name: "News" })).toHaveAttribute("title", "This is the page you are editing.");
  expect(within(screen.getByRole("navigation", { name: "Page location" })).getAllByRole("button").map((b) => b.textContent)).toEqual(["All pages", "Home", "Harbour"]);
  expect(asked.map(({ query }) => new URLSearchParams(query).get("parent_id"))).toEqual(["3"]);
  await user.type(screen.getByRole("searchbox", { name: "Search pages" }), "Pla");
  await waitFor(() => expect(new URLSearchParams(asked.at(-1)!.query).get("live_only")).toBe("true"));
});

it("a snippet that is made for a page can point at it", async () => {
  answer("get", "/snippet-types", { types: [{ table: "authors", display_name: "Authors" }] });
  answer("get", "/snippets/authors", { rows: [], total: 0 });
  answer("get", "/snippets/authors/new", { type_name: "Authors", fields: [{ name: "best", label: "Best", kind: "page", live_only: true }] });
  const { asked, admin } = openNews({ name: "author", label: "Author", kind: "snippet", snippet_table: "authors" });
  const user = await admin;
  // A screen reader says for which field the button is.
  const choose = await within(await screen.findByRole("group", { name: "Author" })).findByRole("button", { name: "Choose" });
  expect(choose).toHaveAccessibleDescription("None chosen");
  await user.click(choose);
  await user.click(await screen.findByRole("button", { name: "New entry" }));
  await user.click(await screen.findByRole("button", { name: "Choose page" }));
  expect(await screen.findByRole("button", { name: "News" })).not.toHaveAttribute("aria-disabled");
  expect(screen.getByRole("button", { name: "Plans" })).toHaveAttribute("aria-disabled");
  expect(asked.map(({ query }) => new URLSearchParams(query).get("parent_id"))).toEqual(["3"]);
});

it("a page that is not online yet can be the first one of a site", async () => {
  openNews();
  answer("get", "/sites/new", { fields: [{ name: "root_page", label: "Root page", kind: "page", required: true }] });
  const user = await openAdmin("/settings/sites/new", superuser);
  await user.click(await screen.findByRole("button", { name: "Choose page" }));
  expect(await screen.findByRole("button", { name: "Plans" })).not.toHaveAttribute("aria-disabled");
});
