import { afterEach, expect, it, vi } from "vitest";
import type { RichTextContext } from "../extensions";
import { Text } from "./text";

let text: Text | undefined;
afterEach(() => {
  text?.editor.destroy(); // its timers must not outlive the page of the tests
  vi.unstubAllGlobals();
});

function open(value: string, more: Partial<RichTextContext> = {}, isBeside = false) {
  if (!isBeside) text?.editor.destroy();
  const stored = { value };
  text = new Text({
    value,
    onChange: (next) => (stored.value = next),
    label: "Body",
    readOnly: false,
    allows: () => true,
    actions: document.createElement("span"),
    chooseLink: async () => null,
    chooseImage: async () => null,
    uploadImage: async () => null,
    lookUp: async (address) => ({ title: "", url: address, width: address === "image:90" ? 90 : undefined }),
    extras: {} as never,
    ...more,
  });
  return { text, stored };
}

const TEMPLATE = `
  <h2>Title</h2>
  <p>Some
    text</p>
  <ul>
    <li>One</li>
  </ul>
`;

it.each([
  ["Yours", "HelloYours world"],
  [" and ", "Hello and&nbsp; world"],
  ["Tom &amp; Jerry &lt;b&gt;", "HelloTom &amp; Jerry &lt;b&gt; world"],
  [" <b>so</b>\nit goes", "Hello <strong>so</strong> it goes world"],
  [`<span class="x">word</span><iframe src="/"></iframe>`, "Helloword world"],
  [`<a href="page:7">us</a><img src="image:5">`, `Hello<a href="page:7">us</a><img src="image:5"> world`],
  ["<p>One</p>", "Hello</p><p>One</p><p> world"],
  [TEMPLATE, "Hello</p><h2>Title</h2><p>Some text</p><ul><li>One</li></ul><p> world"],
])("a script inserts %j", (html, want) => {
  const { text, stored } = open("<p>Hello world</p>");
  text.editor.commands.setTextSelection(6);
  text.insert(html);
  expect(stored.value).toBe(`<p>${want}</p>`);
});

it("a picture is as wide as the text says, and an SVG without a word about it as wide as it is", async () => {
  const { text } = open(`<p><img src="image:5"><img src="image:5" width="60"><img src="image:90"><img src="image:90" width="30"><img src="image:5" width="50%"></p>`);
  await new Promise((done) => setTimeout(done));
  const widths = () => [...text.element.querySelectorAll("img[src]")].map((img) => img.getAttribute("width"));
  expect(widths()).toEqual([null, "60", "90", "30", "50%"]);
  text.editor.commands.command(({ tr }) => !!tr.setNodeAttribute(1, "width", "20").setNodeAttribute(4, "width", null));
  expect(widths()).toEqual(["20", "60", "90", "90", "50%"]);
});

it("what is typed is on the site as in the editor: empty lines at the end, and several spaces", () => {
  const { text, stored } = open("<p>Two</p>");
  text.editor.chain().setTextSelection(4).setHardBreak().setHardBreak().setHardBreak().run();
  expect(stored.value).toBe("<p>Two<br><br><br><br></p>"); // of which a browser shows three
  const again = open(stored.value);
  again.text.editor.commands.insertContentAt(1, "Monday    9 ");
  expect(again.stored.value).toBe("<p>Monday&nbsp;&nbsp;&nbsp; 9 Two<br><br><br><br></p>");
  const { text: spaced, stored: seen } = open("<p>One</p><p>Two</p>");
  spaced.editor.commands.insertContentAt(5, { type: "paragraph", content: [{ type: "text", text: " " }] });
  expect(seen.value).toBe("<p>One</p><p><br></p><p>Two</p>"); // or the site would show nothing between them
});

it("a script replaces what is selected, in the text and in its source", () => {
  const { text, stored } = open("<p>Hello world</p><p>again</p>");
  text.editor.commands.setTextSelection({ from: 7, to: 16 });
  expect(text.selection()).toBe("world\nag");
  text.insert("<i>you</i>");
  expect(stored.value).toBe("<p>Hello <em>you</em>ain</p>");

  text.toggleSource(true);
  text.area = Object.assign(document.createElement("textarea"), { value: text.source });
  text.area.setSelectionRange(3, 8);
  expect(text.selection()).toBe("Hello");
  text.insert("Bye,");
  expect(stored.value).toBe("<p>Bye, <em>you</em>ain</p>");
});

// A browser makes these events of what somebody copies or drags.
function give(kind: "paste" | "drop", data: Record<string, string>, files: File[] = []) {
  const event = new Event(kind, { bubbles: true, cancelable: true });
  const from = { files, getData: (type: string) => data[type] ?? "", types: Object.keys(data) };
  Object.assign(event, kind === "paste" ? { clipboardData: from } : { dataTransfer: from, clientX: 0, clientY: 0 });
  text!.editor.view.dom.dispatchEvent(event);
}

it.each([
  ["Rooms: 4 * 5 m and 3 * 4 m", "Rooms: 4 * 5 m and 3 * 4 m"],
  ["Dial *100# or *101# for help", "Dial *100# or *101# for help"],
  ["The fields _id and _name, __init__ and ~~x~~", "The fields _id and _name, __init__ and ~~x~~"],
  ["J. Smith", "J. Smith"], // no list that begins with 10
  ["24. December: closed", "24. December: closed"],
  ["Müller GmbH & Co.KG. Fog lay over the quay.It was cold. See README.md", "Müller GmbH &amp; Co.KG. Fog lay over the quay.It was cold. See README.md"],
  ["www.example.com", `<a href="https://www.example.com">www.example.com</a>`],
  ["See https://example.com/a_b_c. Or mail ada@example.com", `See <a href="https://example.com/a_b_c">https://example.com/a_b_c</a>. Or mail <a href="mailto:ada@example.com">ada@example.com</a>`],
])("%j is pasted as it is, and addresses become links", (plain, want) => {
  const { stored } = open("");
  give("paste", { "text/plain": plain });
  expect(stored.value).toBe(`<p>${want}</p>`);
  const again = open("");
  give("paste", { "text/html": `<p>${plain.replace("&", "&amp;")}</p>`, "text/plain": plain });
  expect(again.stored.value).toBe(`<p>${want}</p>`);
});

it("an address is one link, also when a part of it is bold", () => {
  const { stored } = open("");
  give("paste", { "text/html": "<p>See https://www.<b>example</b>.com/a, <a href='/b'>https://example.com/b</a></p>" });
  expect(stored.value).toBe(`<p>See <a href="https://www.example.com/a">https://www.<strong>example</strong>.com/a</a>, <a href="/b">https://example.com/b</a></p>`);
});

it.each([
  ["info@old.example.org", "info@new.example.org", `<a href="mailto:info@new.example.org">info@new.example.org</a>`],
  ["www.old-ferry.com", "https://ferry.example.com", `<a href="https://ferry.example.com">https://ferry.example.com</a>`],
  ["Ada", "Ines", "Ines"],
  ["the timetable", "https://example.com/times", `<a href="https://example.com/times">the timetable</a>`], // the words get a link
  ["our partner", "www.example.com", `<a href="https://www.example.com">our partner</a>`],
  ["Ada Lovelace", "ada@example.com", `<a href="mailto:ada@example.com">Ada Lovelace</a>`],
  ["the manual", "guide.md", "guide.md"],
  ["the manual", "see https://example.com", `see <a href="https://example.com">https://example.com</a>`],
])("when %s is selected, a pasted %s gives %s", (old, plain, want) => {
  const { text, stored } = open(`<p>See ${old} today</p>`);
  text.editor.commands.setTextSelection({ from: 5, to: 5 + old.length });
  give("paste", { "text/plain": plain });
  expect(stored.value).toBe(`<p>See ${want} today</p>`);
});

it("a selected picture gets the link that is pasted over it", () => {
  const { text, stored } = open(`<p>See <img src="image:5"></p>`);
  text.editor.commands.setNodeSelection(5);
  give("paste", { "text/plain": "https://example.com" });
  expect(stored.value).toBe(`<p>See <a href="https://example.com"><img src="image:5"></a></p>`);
});

it("Tab does not leave a list or a block of code, or the next words would be lost, until Escape was pressed", () => {
  const { text, stored } = open("<ul><li>One</li><li>Two</li></ul><p>End</p><pre><code>if so</code></pre>");
  const { view } = text.editor;
  const isTaken = (key: string) => !view.dom.dispatchEvent(new KeyboardEvent("keydown", { key, keyCode: key === "Tab" ? 9 : 27, bubbles: true, cancelable: true }));
  const at = (words: string) => {
    let found = 0;
    text.editor.state.doc.descendants((node, pos) => void (node.text === words && (found = pos)));
    text.editor.commands.setTextSelection(found + words.length);
  };
  at("One");
  expect(isTaken("Tab")).toBe(true); // although nothing is above it
  at("Two");
  for (let i = 0; i < 2; i++) expect(isTaken("Tab")).toBe(true);
  expect(stored.value).toContain("<ul><li>One<ul><li>Two</li></ul></li></ul>");
  isTaken("Escape");
  expect(isTaken("Tab")).toBe(false);
  view.dom.dispatchEvent(new Event("blur"));
  at("if so");
  expect(isTaken("Tab")).toBe(true);
  expect(stored.value).toContain("<pre><code>if so    </code></pre>");
  at("End");
  expect(isTaken("Tab")).toBe(false);
  text.editor.commands.insertContentAt(3, { type: "image", attrs: { src: "image:5" } });
  text.editor.commands.setNodeSelection(3);
  expect(isTaken("Tab")).toBe(false); // it leads to the alt text
});

it("words that are copied from VS Code stay words", () => {
  const { text, stored } = open("<p>We take .</p>");
  text.editor.commands.setTextSelection(9);
  give("paste", { "text/plain": "the ferry", "text/html": `<div style="font-family: Consolas; white-space: pre;"><div><span>the ferry</span></div></div>`, "vscode-editor-data": `{"mode":"markdown"}` });
  expect(stored.value).toBe("<p>We take the ferry.</p>");
});

it("an address that somebody moves from one text of the admin to another does not become a link by that", () => {
  const { stored } = open("");
  give("paste", { "text/html": `<p data-pm-slice="1 1 []">See https://example.com</p>` });
  expect(stored.value).toBe("<p>See https://example.com</p>");
});

it.each([
  ["4 * 5 m and 3 *", "4 * 5 m and 3 *"],
  ["2 ** 3 ** 2", "2 ** 3 ** 2"],
  ["the fields _id and _", "the fields _id and _"],
  ["very *slanted*", "very <em>slanted</em>"],
  ["very **bold words**", "very <strong>bold words</strong>"],
  ["__a__", "<strong>a</strong>"],
  ["_a_", "<em>a</em>"],
  ["so ~~wrong~~", "so <s>wrong</s>"],
])("whoever types %j gets %s", (typed, want) => {
  const { text, stored } = open("");
  for (const letter of typed) {
    const { from, to } = text.editor.state.selection;
    const { view } = text.editor;
    if (!view.someProp("handleTextInput", (handle) => handle(view, from, to, letter, () => view.state.tr.insertText(letter, from, to)))) view.dispatch(view.state.tr.insertText(letter, from, to));
  }
  expect(stored.value).toBe(`<p>${want}</p>`);
});

it("an image that comes back after its upload has ended has its address, also in another text", async () => {
  vi.stubGlobal("URL", Object.assign(class extends URL {}, { createObjectURL: () => "blob:quay", revokeObjectURL: () => {} }));
  let arrive = (_: { src: string; title: string } | null) => {};
  const uploadImage = () => new Promise<{ src: string; title: string } | null>((done) => (arrive = done));
  const { text, stored } = open("<p>Text</p>", { uploadImage });
  give("paste", {}, [new File(["x"], "quay.png", { type: "image/png" })]);
  const address = /arriving:\d+/.exec(text.editor.getHTML())![0];
  expect(text.waitsFor).toBe(1);
  text.editor.commands.undo();
  arrive({ src: "image:5", title: "Quay" });
  await new Promise((done) => setTimeout(done));
  expect(stored.value).toBe("<p>Text</p>");
  text.editor.commands.redo();
  expect(stored.value).toContain(`<img src="image:5">`);
  const other = open("", { uploadImage });
  give("paste", { "text/html": `<p data-pm-slice="1 1 []"><img src="${address}"></p>` });
  expect(other.stored.value).toBe(`<p><img src="image:5"></p>`);
});

it("an image that goes into another text while it is uploaded arrives there", async () => {
  vi.stubGlobal("URL", Object.assign(class extends URL {}, { createObjectURL: () => "blob:quay", revokeObjectURL: () => {} }));
  let arrive = (_: { src: string; title: string } | null) => {};
  let isIn = () => false;
  const uploadImage = (_: File, isThere = () => true) => {
    isIn = isThere;
    return new Promise<{ src: string; title: string } | null>((done) => (arrive = done));
  };
  const one = open("<p>Text</p>", { uploadImage });
  give("paste", {}, [new File(["x"], "quay.png", { type: "image/png" })]);
  const address = /arriving:\d+/.exec(one.text.editor.getHTML())![0];
  one.text.editor.commands.undo();
  expect(isIn()).toBe(false);
  const other = open("<p></p>", {}, true);
  give("paste", { "text/html": `<p data-pm-slice="1 1 []"><img src="${address}"></p>` });
  expect([isIn(), one.text.waitsFor, other.text.waitsFor]).toEqual([true, 0, 1]);
  arrive({ src: "image:5", title: "Quay" });
  await new Promise((done) => setTimeout(done));
  expect(other.stored.value).toBe(`<p><img src="image:5"></p>`);
  expect(one.stored.value).toBe("<p>Text</p>");
  one.text.editor.destroy();
});

it("the empty line behind a list is there before the first button is pressed, and is no edit", () => {
  const { text, stored } = open("<p>One</p><ul><li>Two</li></ul>");
  expect(text.editor.state.doc.lastChild?.type.name).toBe("paragraph");
  expect(stored.value).toBe("<p>One</p><ul><li>Two</li></ul>");
  expect(text.editor.can().undo()).toBe(false);
});

it("what was set from outside can be undone, and is not reported as an edit", () => {
  const { text, stored } = open("<p>One</p>");
  text.show(TEMPLATE);
  expect(stored.value).toBe("<p>One</p>");
  expect(text.editor.getText()).toContain("Some text");
  text.editor.commands.undo();
  expect(stored.value).toBe("<p>One</p>");
  expect(text.editor.getText()).toBe("One");
});
