import { screen, waitFor, within } from "@testing-library/react";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";

const TAGS = { name: "tags", label: "Tags", kind: "list", of: "snippet", snippet_table: "tags", tag_by: "title" };

function openPage(field: object, user = superuser) {
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
    crumbs: [],
    review: null,
    version: "v1",
    fields: [{ name: "title", label: "Title", kind: "text", value: "News" }, field],
  });
  return openAdmin("/pages/5", user);
}

// tags answers like the server: for the ones in the list, and for what is typed.
function tags(...titles: string[]) {
  return answer("get", "/snippets/tags", ({ query }) => {
    const asked = new URLSearchParams(query);
    const all = titles.map((title, i) => ({ id: i + 1, cells: [title] }));
    const ids = asked.get("ids")?.split(",").map(Number);
    const rows = all.filter(({ id, cells }) => (ids ? ids.includes(id) : cells[0].toLowerCase().includes(asked.get("q")!.toLowerCase())));
    return { rows, total: rows.length };
  });
}

const chosen = (name: string) => within(screen.getByRole("group", { name })).queryAllByRole("link").map((l) => l.textContent);

it("a tag that somebody else has added a moment ago is taken", async () => {
  const known = ["harbour"];
  answer("get", "/snippets/tags", ({ query }) => {
    const asked = new URLSearchParams(query);
    const rows = known.map((title, i) => ({ id: i + 1, cells: [title] })).filter(({ id, cells }) => (asked.get("ids") ? asked.get("ids")!.split(",").includes(String(id)) : cells[0].includes(asked.get("q")!)));
    return { rows, total: rows.length };
  });
  const sent = answer("post", "/snippets/tags", () => {
    known.push("fog");
    return Response.json({ error: "There is already an entry with this title.", fields: ["title"] }, { status: 400 });
  });
  const user = await openPage({ ...TAGS, value: '["1"]' });
  await waitFor(() => expect(chosen("Tags")).toEqual(["harbour"]));
  await user.type(screen.getByRole("combobox", { name: "Tags" }), "fog{Enter}");
  await waitFor(() => expect(chosen("Tags")).toEqual(["harbour", "fog"]));
  expect(sent.map((r) => r.body)).toEqual([{ title: "fog" }]);
});

it("a tag that is refused says why, and the words stay", async () => {
  tags("harbour");
  answer("post", "/snippets/tags", { error: "Title must be at most 5 characters.", fields: ["title"] }, 400);
  const user = await openPage(TAGS);
  const box = await screen.findByRole("combobox", { name: "Tags" });
  await user.type(box, "night ferry{Enter}");
  expect(await screen.findByText("Title must be at most 5 characters.")).toBeInTheDocument();
  expect(box).toHaveValue("night ferry");
  expect(box).toHaveAttribute("aria-invalid", "true");
  await user.type(box, "{Backspace}");
  expect(screen.queryByText("Title must be at most 5 characters.")).not.toBeInTheDocument();
});

it("a tag that is refused while the next one is typed says which one it was", async () => {
  tags("harbour");
  let refuse = () => {};
  const sent = answer("post", "/snippets/tags", () => new Promise<Response>((done) => (refuse = () => done(Response.json({ error: "Title must be at most 5 characters.", fields: ["title"] }, { status: 400 })))));
  const user = await openPage(TAGS);
  const box = await screen.findByRole("combobox", { name: "Tags" });
  await user.type(box, "night ferry{Enter}f");
  await waitFor(() => expect(sent).toHaveLength(1));
  refuse();
  expect(await screen.findByText("“night ferry” was not added. Title must be at most 5 characters.")).toBeInTheDocument();
  expect(box).toHaveValue("f");
});

it("whoever types quickly gets each of the words, in their order", async () => {
  const known = ["harbour"];
  answer("get", "/snippets/tags", async ({ query }) => {
    await new Promise((done) => setTimeout(done, 100));
    const asked = new URLSearchParams(query);
    const rows = known.map((title, i) => ({ id: i + 1, cells: [title] })).filter(({ id, cells }) => (asked.get("ids") ? asked.get("ids")!.split(",").includes(String(id)) : cells[0].includes(asked.get("q")!)));
    return Response.json({ rows, total: rows.length });
  });
  answer("post", "/snippets/tags", ({ body }) => ({ id: known.push(body.title) }));
  const user = await openPage(TAGS);
  const box = await screen.findByRole("combobox", { name: "Tags" });
  await user.type(box, "sea{Enter}harbour{Enter}ice,");
  expect(box).toHaveValue("");
  await waitFor(() => expect(chosen("Tags")).toEqual(["sea", "harbour", "ice"]));
  expect(known).toEqual(["harbour", "sea", "ice"]);
});

it("Enter takes the marked tag of the list, and without a list what is typed, as the hint says", async () => {
  tags("winter", "wood");
  const sent = answer("post", "/snippets/tags", { id: 9 });
  const user = await openPage(TAGS);
  const box = await screen.findByRole("combobox", { name: "Tags" });
  await user.type(box, "win");
  await waitFor(() => expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["winter", "Add “win”"]));
  await user.keyboard("{Escape}");
  expect(screen.queryByRole("option")).not.toBeInTheDocument();
  expect(screen.getByText("Press Enter to add “win”.")).toBeInTheDocument();
  await user.keyboard("{Enter}");
  await waitFor(() => expect(sent.map((r) => r.body)).toEqual([{ title: "win" }]));
});

it("while the answer to the last letters is on its way, nothing in the list is marked, unless the arrow keys do so", async () => {
  const known = ["winter", "wood"].map((title, i) => ({ id: i + 1, cells: [title] }));
  let isSlow = false;
  answer("get", "/snippets/tags", async ({ query }) => {
    const asked = new URLSearchParams(query);
    if (isSlow) await new Promise((done) => setTimeout(done, 300));
    const rows = known.filter(({ id, cells }) => (asked.get("ids") ? asked.get("ids")!.split(",").includes(String(id)) : cells[0].includes(asked.get("q")!)));
    return Response.json({ rows, total: rows.length });
  });
  const sent = answer("post", "/snippets/tags", ({ body }) => ({ id: known.push({ id: known.length + 1, cells: [body.title] }) }));
  const user = await openPage(TAGS);
  const box = await screen.findByRole("combobox", { name: "Tags" });
  const type = async (more: string) => {
    isSlow = false;
    await user.type(box, "w");
    await waitFor(() => expect(screen.getAllByRole("option").at(-1)).toHaveTextContent("Add “w”"));
    expect(screen.getAllByRole("option")[0]).toHaveAttribute("aria-selected", "true");
    isSlow = true;
    await user.type(box, more);
    expect(screen.getAllByRole("option").map((o) => [o.textContent, o.getAttribute("aria-selected")])).toEqual([["wood", "false"]]); // and not the others
  };
  await type("oo");
  await user.keyboard("{ArrowDown}{Enter}");
  await waitFor(() => expect(chosen("Tags")).toEqual(["wood"]));
  expect(sent).toEqual([]);
  await user.click(screen.getByRole("button", { name: "Remove: wood" }));
  await type("oo");
  await user.keyboard("{Enter}");
  await waitFor(() => expect(chosen("Tags")).toEqual(["woo"]));
  expect(sent.map((r) => r.body)).toEqual([{ title: "woo" }]);
});

it("who may not add snippets chooses only from those that are there", async () => {
  tags("harbour", "night ferry");
  const sent = answer("post", "/snippets/tags", {}, 403);
  const user = await openPage(TAGS, { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit", "snippet:view"] });
  const box = await screen.findByRole("combobox", { name: "Tags" });
  expect(box).toHaveAttribute("placeholder", "Type to find");
  await user.type(box, "ferry");
  await waitFor(() => expect(screen.getAllByRole("option").map((o) => o.textContent)).toEqual(["night ferry"]));
  await user.type(box, "man{Enter}");
  expect(await screen.findByText("There is no “ferryman”.")).toBeInTheDocument();
  expect(box).toHaveValue("ferryman");
  expect(chosen("Tags")).toEqual([]);
  expect(sent).toEqual([]);
});

it("who may not see images can neither add any nor see which there are", async () => {
  const asked = answer("get", "/media", {}, 403);
  await openPage({ name: "gallery", label: "Gallery", kind: "list", of: "image", value: '["3","4"]' }, { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view", "page:edit"] });
  expect(await screen.findByText("Image #3")).toBeInTheDocument();
  expect(screen.getByText("Your group may not see images.")).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: "Add images" })).not.toBeInTheDocument();
  expect(asked).toEqual([]);
});

it("in a dialog for one more, another choice takes the place of the first", async () => {
  answer("get", "/media", ({ query }) => {
    const images = [3, 4, 5].map((id) => ({ id, title: `Picture ${id}`, file_url: `/media/${id}.png`, width: 4, height: 3 }));
    const ids = new URLSearchParams(query).get("ids")?.split(",").map(Number);
    return { images: images.filter(({ id }) => !ids || ids.includes(id)), total: 3 };
  });
  const user = await openPage({ name: "gallery", label: "Gallery", kind: "list", of: "image", value: '["3"]', min: 2, max: 2 });
  expect(await screen.findByText("at least 2, at most 2")).toBeInTheDocument();
  await user.click(screen.getByRole("button", { name: "Add images" }));
  await user.click(await screen.findByRole("option", { name: /Picture 4/ }));
  await user.click(screen.getByRole("option", { name: /Picture 5/ }));
  await user.click(screen.getByRole("button", { name: "Add 1 image" }));
  await waitFor(() => expect(chosen("Gallery")).toEqual(["Picture 3", "Picture 5"]));
  expect(screen.queryByRole("button", { name: "Add images" })).not.toBeInTheDocument();
});
