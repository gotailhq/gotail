import { afterEach, expect, it } from "vitest";
import { Text } from "./text";

let text: Text | undefined;
afterEach(() => text?.editor.destroy()); // its timers must not outlive the page of the tests

function open(value: string) {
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
  [" and ", "Hello and  world"],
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

it("what was set from outside can be undone, and is not reported as an edit", () => {
  const { text, stored } = open("<p>One</p>");
  text.show(TEMPLATE);
  expect(stored.value).toBe("<p>One</p>");
  expect(text.editor.getText()).toContain("Some text");
  text.editor.commands.undo();
  expect(stored.value).toBe("<p>One</p>");
  expect(text.editor.getText()).toBe("One");
});
