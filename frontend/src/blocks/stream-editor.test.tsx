import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it } from "vitest";
import { openAdmin } from "../../test/admin";
import { answer, superuser } from "../../test/server";
import type { BlockView } from "../types";
import { wordsOf } from "./gist";
import type { StreamItem } from "./streamfield";

const text = (type: string, label: string, more: Partial<BlockView> = {}): BlockView => ({ type, label, kind: "text", icon: "text", description: `About ${label}`, category: "Field", ...more });

function openStory(allowed: BlockView[], items: StreamItem[] = [], user = superuser) {
  answer("get", "/pages/5", {
    page: { id: 5, title: "News", type: "models.Article", type_label: "Article", live: false, numchild: 0 },
    crumbs: [],
    review: null,
    version: "v1",
    fields: [{ name: "body", label: "Body", kind: "stream", value: JSON.stringify({ items }), allowed_blocks: allowed }],
  });
  return openAdmin("/pages/5", user);
}

const options = () => screen.getAllByRole("option").map((option) => option.textContent);
const heads = () => within(screen.getByRole("list", { name: "Body" })).getAllByRole("button", { expanded: true }).map((head) => head.textContent);

it("an empty list shows the kinds with what they are for, below their headings", async () => {
  await openStory([text("title", "Title"), text("quote", "Quote", { category: "Text" }), text("own", "Own", { category: undefined, icon: "icons/own.svg" })]);
  await screen.findByText("Nothing here yet. Start with one of these:");
  await waitFor(() => expect(options()).toEqual(["TitleAbout Title", "QuoteAbout Quote", "OwnAbout Own"]));
  for (const heading of ["Field", "Text", "Made for this site"]) expect(screen.getByText(heading, { exact: true })).toBeInTheDocument();
  expect(screen.getByRole("option", { name: /^Own/ }).querySelector("img")).toHaveAttribute("src", "/static/icons/own.svg");
  expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();
});

it("many kinds can be searched", async () => {
  const many = Array.from({ length: 13 }, (_, i) => text(`kind_${i}`, `Kind ${i}`));
  await openStory([...many.slice(1), text("quote", "Block quote")], [{ type: "kind_1", value: "One" }]);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Add block" }));
  const box = await screen.findByRole("searchbox", { name: "Search for a block" });
  await waitFor(() => expect(box).toHaveFocus());
  await user.type(box, "QUO");
  await waitFor(() => expect(options()).toEqual(["Block quote"]));
  await user.type(box, "x");
  expect(await screen.findByText("There is no such block.")).toBeInTheDocument();
  await user.clear(box);
  await user.type(box, "quote{ArrowDown}{Enter}");
  await waitFor(() => expect(heads()).toEqual(["Kind 1", "Block quote"]));
});

it("a story that may only be seen has nothing to add with", async () => {
  await openStory([text("title", "Title"), text("quote", "Quote")], [{ type: "title", value: "One" }, { type: "quote", value: "Two" }], { ...superuser, is_superuser: false, permissions: ["admin:access", "page:view"] });
  expect(await screen.findByRole("list", { name: "Body" })).toBeInTheDocument();
  expect(screen.queryByRole("button", { name: /^Add block/ })).not.toBeInTheDocument();
});

it("a folded block says its first words, whatever holds them", () => {
  const words = (kind: string, value: unknown, more: Partial<BlockView> = {}) => wordsOf({ type: kind, label: "", kind, ...more }, value);
  expect(words("rich_text", "<h2>Fog</h2><p>It came &amp;\n went.</p>")).toBe("Fog It came & went.");
  expect(words("text", "  Quay ")).toBe("Quay");
  expect(words("number", 0)).toBe("0");
  expect(words("number", null)).toBe("");
  const options = [{ value: "l", label: "Left" }, { value: "r", label: "Right" }];
  expect(words("choice", "r", { options })).toBe("Right");
  expect(words("multi_choice", ["r", "l"], { options })).toBe("Left, Right");
  for (const [kind, value] of [["checkbox", true], ["image_chooser", 7], ["snippet_chooser", { snippet_type: "authors", snippet_id: 1 }], ["raw_json", { a: "b" }], ["choice", "gone"]] as const) expect(words(kind, value)).toBe("");
});
