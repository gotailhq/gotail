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
  const stars = [{ value: "1", label: "One star" }, { value: "2", label: "Two stars" }];
  expect(words("choice", 2, { options: stars })).toBe("Two stars");
  expect(words("multi_choice", [2, 1], { options: stars })).toBe("One star, Two stars");
  for (const [kind, value] of [["checkbox", true], ["image_chooser", 7], ["snippet_chooser", { snippet_type: "authors", snippet_id: 1 }], ["raw_json", { a: "b" }], ["choice", "gone"]] as const) expect(words(kind, value)).toBe("");
});

it("a field of a block has a star, a help line and a menu, as a field of a page has", async () => {
  const side = [{ value: "left", label: "On the left" }, { value: "right", label: "On the right" }];
  const teaser = {
    type: "teaser",
    label: "Teaser",
    kind: "struct",
    fields: [
      { name: "title", label: "Title", required: true, help: "In a few words.", block: { type: "title", label: "Title", kind: "text", max_length: 20 } },
      { name: "side", label: "Side", required: true, block: { type: "side", label: "Side", kind: "choice", options: side } },
      { name: "level", label: "Level", help: "For the list.", block: { type: "level", label: "Level", kind: "choice", options: [{ value: "1", label: "One" }, { value: "2", label: "Two" }] } },
      { name: "days", label: "Days", block: { type: "days", label: "Days", kind: "multi_choice", options: [{ value: "6", label: "Saturday" }, { value: "7", label: "Sunday" }] } },
    ],
  };
  const sent = answer("put", "/pages/5", { version: "v2" });
  await openStory([teaser, { type: "line", label: "Line", kind: "struct", fields: [] }], [{ type: "teaser", value: { title: "", side: "", level: 2, days: [7] } }, { type: "line", value: {} }]);
  const user = userEvent.setup();
  expect(await screen.findByRole("textbox", { name: /^Title/ })).toBeInTheDocument();
  expect(screen.getAllByText("(required)")).toHaveLength(2);
  expect(screen.getByText("In a few words.")).toBeInTheDocument();
  expect(screen.getByText("For the list.")).toBeInTheDocument();
  expect(screen.getByText("There is nothing to fill in here.")).toBeInTheDocument();
  const menu = async (name: string) => {
    await user.click(screen.getByRole("button", { name: new RegExp(name) }));
    return (await screen.findAllByRole("option")).map((o) => o.textContent);
  };
  expect(await menu("Side")).toEqual(["On the left", "On the right"]); // nobody can choose nothing
  await user.click(screen.getByRole("option", { name: "On the right" }));
  expect(screen.getByRole("button", { name: /Level/ })).toHaveTextContent("Two");
  expect(await menu("Level")).toEqual(["None", "One", "Two"]);
  await user.click(screen.getByRole("option", { name: "One" }));
  expect(screen.getByRole("checkbox", { name: "Sunday" })).toBeChecked();
  await user.click(screen.getByRole("checkbox", { name: "Saturday" }));
  await user.type(screen.getByRole("textbox", { name: /^Title/ }), "The Marie");
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(JSON.parse(sent[0].body.body).items[0].value).toEqual({ title: "The Marie", side: "right", level: "1", days: ["6", "7"] }); // in the order in which they are offered
});

it("a button that nobody has filled in offers the words that it starts with, and any other part that is missing is empty", async () => {
  const block = { type: "button", label: "Button", kind: "struct", fields: [{ name: "words", label: "Words", block: text("words", "Words") }, { name: "to", label: "To", block: text("to", "To") }] };
  const [button, title] = [{ words: "Read more", to: "" }, { words: "Fog", to: "" }];
  const teaser = {
    type: "teaser",
    label: "Teaser",
    kind: "struct",
    fields: [
      { name: "button", label: "Button", optional: true, default: button, block },
      { name: "title", label: "Title", default: title, block },
      { name: "tour", label: "Tour", optional: true, block: { type: "tour", label: "Tour", kind: "struct", fields: [{ name: "guide", label: "Guide", block: text("guide", "Guide") }, { name: "seats", label: "Seats", default: 0, block: { type: "seats", label: "Seats", kind: "number" } }] } },
    ],
  };
  const sent = answer("put", "/pages/5", { version: "v2" });
  await openStory([teaser], [{ type: "teaser", value: { button: null } }]);
  const words = await screen.findAllByRole("textbox", { name: "Words" });
  expect(words.map((box) => (box as HTMLInputElement).value)).toEqual(["Read more", ""]);
  const user = userEvent.setup();
  await user.type(screen.getAllByRole("textbox", { name: "To" })[0], "/quay");
  await user.type(screen.getByRole("textbox", { name: "Guide" }), "I");
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(JSON.parse(sent[0].body.body).items[0].value).toEqual({ button: { words: "Read more", to: "/quay" }, tour: { guide: "I", seats: 0 } });
});

it("a block whose old content does not fit its form any more starts empty", async () => {
  const mood = { type: "mood", label: "Mood", kind: "struct", fields: [{ name: "given", label: "Given", block: text("given", "Given") }] };
  const sent = answer("put", "/pages/5", { version: "v2" });
  await openStory([mood], [{ type: "mood", value: "calm" }, { type: "mood", value: ["calm"] }]);
  const user = userEvent.setup();
  for (const box of await screen.findAllByRole("textbox", { name: "Given" })) await user.type(box, "w");
  await user.click(screen.getByRole("button", { name: "Save draft" }));
  await waitFor(() => expect(sent).toHaveLength(1));
  expect(JSON.parse(sent[0].body.body).items.map((item: StreamItem) => item.value)).toEqual([{ given: "w" }, { given: "w" }]);
});
