import { Editor } from "@tiptap/core";
import { afterEach, expect, it } from "vitest";
import { clean, extensionsFor, read, write, type Allows } from "./html";

let editor: Editor | undefined;
afterEach(() => editor?.destroy());

const everything = () => true;
function open(html: string, allows: Allows = everything) {
  editor?.destroy();
  editor = new Editor({ extensions: extensionsFor(async (address) => ({ title: "", url: address }), allows) });
  editor.commands.setContent(read(html, editor.schema, allows));
  return editor;
}
const through = (html: string, allows?: Allows) => write(open(html, allows).state.doc);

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
  `<pre><code>\n\nfunc main() {}</code></pre>`,
  `<table><thead><tr><th>Day</th><th>Hours</th></tr></thead><tbody><tr><td>Monday</td><td><strong>9–17</strong></td></tr><tr><td colspan="2">closed</td></tr></tbody></table>`,
  `<p>One</p><p><br></p><p>Two</p>`,
  `<p>One<br>two<br><br></p><ul><li>Three<br><br><ul><li>Four</li></ul></li></ul><table><tbody><tr><td><strong>Five</strong><br><br></td></tr></tbody></table>`,
  `<p>Monday&nbsp;&nbsp;&nbsp; 9 to 5</p>`,
  `<ol><li><h3>One</h3><p>More</p></li><li><ul><li>Two</li></ul></li><li><table><tbody><tr><td>Three</td></tr></tbody></table></li></ol>`,
])("keeps %s", (html) => {
  expect(through(html)).toBe(html);
});

it.each([
  [`plain words`, `<p>plain words</p>`],
  // The same text as in core/richtext/richtext_test.go: the site shows it like that.
  [`One.\r\nStill one.\r\n\r\nTwo & 1 < 3.\n\n\nWrite to <ada@harbour.example>`, `<p>One.<br>Still one.</p><p>Two &amp; 1 &lt; 3.</p><p>Write to &lt;ada@harbour.example&gt;</p>`],
  [`One\n\u00a0\nharbour.example/?day=2&region=3&amp;x`, `<p>One</p><p>harbour.example/?day=2&amp;region=3&amp;x</p>`],
  [` \n`, ``],
  [`<h1>Title</h1><h5>Small</h5>`, `<h2>Title</h2><h4>Small</h4>`],
  [`<br>`, ``],
  [`<p>One<br></p><p>Two<br><br></p><h2><strong>Three<br></strong></h2>`, `<p>One</p><p>Two<br><br></p><h2><strong>Three</strong></h2>`],
  [`<ul><li>One<br><ul><li>Two</li></ul></li></ul>`, `<ul><li>One<ul><li>Two</li></ul></li></ul>`],
  [`<p>\n  Monday<br>\n  Tuesday<br>\n</p><ul><li>Monday<br> </li></ul>`, `<p>Monday<br>Tuesday</p><ul><li>Monday</li></ul>`],
  [`<p>One</p><br><p>Two</p>\n<br>\n<p>Three</p><div><br></div><ul><li>Four</li></ul><br><br>`, `<p>One</p><p><br></p><p>Two</p><p><br></p><p>Three</p><p><br></p><ul><li>Four</li></ul><p><br><br></p>`],
  [`<ul><li><br></li><li><b><br></b></li></ul>`, `<ul><li></li><li></li></ul>`],
  [`<b>bold</b> <i>slanted</i> <strike>gone</strike>`, `<p><strong>bold</strong> <em>slanted</em> <s>gone</s></p>`],
  [`<div><div>One</div><div>Two</div></div>`, `<p>One</p><p>Two</p>`],
  [`<p style="color:red" class="x">a <span style="font-size:90px">b</span></p>`, `<p>a b</p>`],
  [`<p>a<script>alert(1)</script><a href="javascript:alert(1)">b</a></p>`, `<p>ab</p>`],
  [`<p>a<img src="data:image/gif;base64,R0lGODlhAQABAAAAACw=">b</p>`, `<p>ab</p>`],
  [`<p>a<img src="file:///C:/Temp/image001.png">b</p>`, `<p>ab</p>`],
  [`<p><a href="/x" target="_blank" rel="noopener" class="button">x</a></p>`, `<p><a href="/x">x</a></p>`],
  // As the site shows it: it leaves the first one out, and the others with a space or half a sign.
  [`<p><a href="sms:+4930123">Text us</a> or <a href="tel:+49 30 123">call</a>: <a href="https://example.com/50%-off">50% off</a></p>`, `<p>Text us or <a href="tel:+49%2030%20123">call</a>: <a href="https://example.com/50%25-off">50% off</a></p>`],
  [`<ul><li><p>One</p></li></ul><p></p><p></p>`, `<ul><li>One</li></ul>`],
  [`<table><tr><td><p>a</p></td><td></td></tr></table>`, `<table><tbody><tr><td>a</td><td></td></tr></tbody></table>`],
  [`<table><tr><td width="64" align="right">12</td></tr></table>`, `<table><tbody><tr><td>12</td></tr></tbody></table>`],
  [`<ol><li> <a href="/x"><div><h3>One</h3></div></a></li><li>Two</li></ol>`, `<ol><li><h3><a href="/x">One</a></h3></li><li>Two</li></ol>`],
  [`<pre>two\n  lines</pre>`, `<pre><code>two\n  lines</code></pre>`],
  // As a browser shows it: a line break between two words is a space, whatever tags are around it.
  [`<p>\n  <strong>Monday</strong>\n  <em>nine to five</em>\n</p>`, `<p><strong>Monday</strong> <em>nine to five</em></p>`],
  [`<p><a href="/a">A</a>\n<a href="/b">B</a></p>`, `<p><a href="/a">A</a> <a href="/b">B</a></p>`],
  [`<ul>\n  <li>One\n    <b>two</b>\n<i>three</i></li>\n</ul>`, `<ul><li>One <strong>two</strong> <em>three</em></li></ul>`],
  [`<pre><span>a</span>\n<span>  b</span><br>c</pre>`, `<pre><code>a\n  b\nc</code></pre>`],
  [`<pre><code><div>a</div><div>b</div></code></pre>`, `<pre><code>a</code></pre><p><code>b</code></p>`],
])("turns %s into %s", (html, want) => {
  expect(through(html)).toBe(want);
});

it.each([
  ["an empty line in Google Docs", `<p>One</p><br><p>Two</p>`, `<p>One</p><p><br></p><p>Two</p>`],
  ["an empty line in LibreOffice", `<p>One</p><p><br/></p><p><span>Two<br></span></p>`, `<p>One</p><p><br></p><p>Two</p>`],
  ["one cell of Excel", `<table><colgroup><col></colgroup><tr><td class="xl65">12.50</td></tr></table>`, `<p>12.50</p>`],
  ["the points of a contract", `<ol type="a"><li>One</li><li>Two</li></ol>`, `<ol type="a"><li>One</li><li>Two</li></ol>`],
  ["two paragraphs from Slack", `<span>Hello</span><span data-stringify-type="paragraph-break"></span><span>second</span>`, `<p>Hello<br><br>second</p>`],
  ["two cells of Excel", `<table><tr><td>12.50</td><td>13</td></tr></table>`, `<table><tbody><tr><td>12.50</td><td>13</td></tr></tbody></table>`],
])("pastes %s as it was", (_, html, want) => {
  expect(through(clean(html, everything))).toBe(want);
});

it("joins the lists of Word on the web", () => {
  const item = (tag: string, level: number, text: string) =>
    `<div class="ListContainerWrapper"><${tag}><li data-aria-level="${level}"><p><span>${text}</span><span class="EOP">&nbsp;</span></p></li></${tag}></div>`;
  expect(through(clean(`${item("ul", 1, "One")}${item("ul", 2, "One a")}${item("ul", 2, "One b")}${item("ul", 1, "Two")}${item("ol", 2, "First")}<p>Text</p>${item("ol", 1, "Three")}`, everything))).toBe(
    "<ul><li>One<ul><li>One a</li><li>One b</li></ul></li><li>Two<ol><li>First</li></ol></li></ul><p>Text</p><ol><li>Three</li></ol>"
  );
});

it("does not try to load an image by its reference", () => {
  open(`<p><img src="image:5"></p>`);
  write(editor!.state.doc);
  expect(editor!.view.dom.querySelector("img")).not.toHaveAttribute("src", "image:5");
});

it("makes lists of what Word calls lists", () => {
  const item = (level: number, bullet: string, text: string) =>
    `<p class=MsoListParagraph style='mso-list:l0 level${level} lfo1'><span style='mso-list:Ignore'>${bullet}<span>&nbsp;&nbsp;</span></span>${text}</p>`;
  expect(through(clean(`${item(1, "·", "One")}${item(2, "o", "One a")}${item(1, "·", "Two")}<p>Text</p>${item(1, "1.", "First")}`, everything))).toBe(
    "<ul><li>One<ul><li>One a</li></ul></li><li>Two</li></ul><p>Text</p><ol><li>First</li></ol>"
  );
});

it("keeps the letters of a list of Word", () => {
  const item = (bullet: string, text: string) => `<p class=MsoListParagraph style='mso-list:l0 level1 lfo1'><span style='mso-list:Ignore'>${bullet}</span>${text}</p>`;
  expect(through(clean(`${item("a)", "One")}${item("b)", "Two")}`, everything))).toBe(`<ol type="a"><li>One</li><li>Two</li></ol>`);
});

it("goes on counting where a list of Word goes on", () => {
  const item = (bullet: string, text: string) => `<p class=MsoListParagraph style='mso-list:l0 level1 lfo1'><span style='mso-list:Ignore'>${bullet}</span>${text}</p>`;
  expect(through(clean(`${item("1.", "One")}${item("2.", "Two")}<p>Text</p>${item("3.", "Three")}`, everything))).toBe(
    `<ol><li>One</li><li>Two</li></ol><p>Text</p><ol start="3"><li>Three</li></ol>`
  );
});

it.each([
  ["a heading", `<h2 style="font-weight: 700">Two <a href="/x" style="font-weight: 700">three</a></h2>`, `<h2>Two <a href="/x">three</a></h2>`],
  ["a head of a table", `<table><tr><th style="font-weight: bold">Day</th></tr><tr><td>Mon</td></tr></table>`, `<table><thead><tr><th>Day</th></tr></thead><tbody><tr><td>Mon</td></tr></tbody></table>`],
  ["a website with medium text", `<p style="font-weight: 500">One <b style="font-weight: 700">two</b></p>`, `<p>One <strong>two</strong></p>`],
])("takes no bold or underlined text from the style of %s", (_, html, want) => {
  expect(through(clean(html, everything))).toBe(want);
});

// The same texts as in core/richtext/features_test.go: the server does it as well.
it.each([
  ["table", `<p>a</p><table><thead><tr><th>Day</th><th>Hours</th></tr></thead><tbody><tr><td><p>Mon</p><p>Tue</p></td><td></td></tr></tbody></table><p>b</p>`,
    `<p>a</p><p>Day</p><p>Hours</p><p>Mon</p><p>Tue</p><p>b</p>`],
  ["h3 h4", `<h2>2</h2><h3>3</h3><h4>4</h4>`, `<h2>2</h2><h2>3</h2><h2>4</h2>`],
  ["h2 h3", `<h2>2</h2><h3>3</h3><h4>4</h4>`, `<h4>2</h4><h4>3</h4><h4>4</h4>`],
  ["h2 h3 h4 code-block", `<h2>2 <em>x</em></h2><pre><code>a</code></pre>`, `<p>2 <em>x</em></p><p><code>a</code></p>`],
  ["code", `<p>a <code>b</code></p><pre><code>c</code></pre>`, `<p>a b</p><pre><code>c</code></pre>`],
  ["image hr", `<p>a <img src="image:5">b</p><hr>`, `<p>a b</p>`],
  ["ul", `<ul><li>a</li><li>b</li></ul>`, `<ol><li>a</li><li>b</li></ol>`],
  ["ul ol", `<ul><li>a <strong>x</strong><ul><li>b</li></ul></li><li><p>c</p></li></ul>`, `<p>a <strong>x</strong></p><p>b</p><p>c</p>`],
  ["blockquote link", `<blockquote><p>a <a href="page:7">b</a></p></blockquote>`, `<p>a b</p>`],
  ["bold italic underline strikethrough superscript subscript", `<p><strong>b</strong> <em>c</em> <u>d</u> <s>e</s> <sub>f</sub> <sup>g</sup></p>`, `<p>b c d e f g</p>`],
])("without %s keeps the words of %s", (names, html, want) => {
  const allows = (feature: string) => !names.split(" ").includes(feature);
  expect(through(html, allows)).toBe(want);
  expect(through(clean(html, allows), allows)).toBe(want);
});
