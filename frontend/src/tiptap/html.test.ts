import { Editor } from "@tiptap/core";
import { afterEach, expect, it } from "vitest";
import { clean, extensionsFor, read, write } from "./html";

let editor: Editor | undefined;
afterEach(() => editor?.destroy());

function open(html: string) {
  editor = new Editor({ extensions: extensionsFor(async (address) => ({ title: "", url: address })), content: read(html) });
  return editor;
}
const through = (html: string) => write(open(html).state.doc);

it.each([
  "",
  `<p>One <strong>bold</strong>, <em>slanted</em>, <u>underlined</u>, <s>gone</s> and <code>x &lt; 1</code></p>`,
  `<p>H<sub>2</sub>O and x<sup>2</sup><br>a second line</p>`,
  `<h2>Two</h2><h3>Three</h3><h4>Four</h4>`,
  `<p><a href="page:7">us</a> <a href="document:3#page=2">times</a> <a href="https://example.com/a?b=1&amp;c=2">there</a> <a href="mailto:a@example.com">mail</a> <a href="#prices">prices</a> <a href="/about/">about</a></p>`,
  `<p>See <img src="image:5" alt="A crane"> and <img src="/media/cat.jpg" width="300" height="200"></p>`,
  `<ul><li>One</li><li>Two<ul><li>Two a</li></ul></li></ul><ol start="3"><li>Three</li></ol>`,
  `<ul><li><p>One</p><p>More of one</p></li><li>Two</li></ul>`,
  `<blockquote><p>First.</p><p>Second.</p></blockquote><hr><p>End</p>`,
  `<pre><code>if x &lt; 1 {\n\treturn\n}</code></pre>`,
  `<table><thead><tr><th>Day</th><th>Hours</th></tr></thead><tbody><tr><td>Monday</td><td><strong>9–17</strong></td></tr><tr><td colspan="2">closed</td></tr></tbody></table>`,
  `<p>One</p><p><br></p><p>Two</p>`,
])("keeps %s", (html) => {
  expect(through(html)).toBe(html);
});

it.each([
  [`plain words`, `<p>plain words</p>`],
  [`<h1>Title</h1><h5>Small</h5>`, `<h2>Title</h2><h4>Small</h4>`],
  [`<br>`, ``],
  [`<p>One<br></p><p>Two<br><br></p>`, `<p>One</p><p>Two<br></p>`],
  [`<b>bold</b> <i>slanted</i> <strike>gone</strike>`, `<p><strong>bold</strong> <em>slanted</em> <s>gone</s></p>`],
  [`<div><div>One</div><div>Two</div></div>`, `<p>One</p><p>Two</p>`],
  [`<p style="color:red" class="x">a <span style="font-size:90px">b</span></p>`, `<p>a b</p>`],
  [`<p>a<script>alert(1)</script><a href="javascript:alert(1)">b</a></p>`, `<p>ab</p>`],
  [`<p>a<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">b</p>`, `<p>ab</p>`],
  [`<p><a href="/x" target="_blank" rel="noopener" class="button">x</a></p>`, `<p><a href="/x">x</a></p>`],
  [`<ul><li><p>One</p></li></ul><p></p><p></p>`, `<ul><li>One</li></ul>`],
  [`<table><tr><td><p>a</p></td><td></td></tr></table>`, `<table><tbody><tr><td>a</td><td></td></tr></tbody></table>`],
  [`<pre>two\n  lines</pre>`, `<pre><code>two\n  lines</code></pre>`],
])("turns %s into %s", (html, want) => {
  expect(through(html)).toBe(want);
});

it("does not try to load an image by its reference", () => {
  open(`<p><img src="image:5"></p>`);
  write(editor!.state.doc);
  expect(editor!.view.dom.querySelector("img")).not.toHaveAttribute("src", "image:5");
});

it("makes lists of what Word calls lists", () => {
  const item = (level: number, bullet: string, text: string) =>
    `<p class=MsoListParagraph style='mso-list:l0 level${level} lfo1'><span style='mso-list:Ignore'>${bullet}<span>&nbsp;&nbsp;</span></span>${text}</p>`;
  expect(through(clean(`${item(1, "·", "One")}${item(2, "o", "One a")}${item(1, "·", "Two")}<p>Text</p>${item(1, "1.", "First")}`))).toBe(
    "<ul><li>One<ul><li>One a</li></ul></li><li>Two</li></ul><p>Text</p><ol><li>First</li></ol>"
  );
});
