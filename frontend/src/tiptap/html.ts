// What a rich text can hold, and the HTML that is stored for it.

import { markInputRule, type AnyExtension, type Extensions } from "@tiptap/core";
import { CodeBlock } from "@tiptap/extension-code-block";
import { Heading } from "@tiptap/extension-heading";
import { Image } from "@tiptap/extension-image";
import { Link } from "@tiptap/extension-link";
import { Subscript } from "@tiptap/extension-subscript";
import { Superscript } from "@tiptap/extension-superscript";
import { Table, TableCell, TableHeader, TableRow } from "@tiptap/extension-table";
import { StarterKit } from "@tiptap/starter-kit";
import { DOMSerializer, DOMParser as Parser, Fragment, Slice, type Node as Doc, type Schema } from "@tiptap/pm/model";
import { find } from "linkifyjs";
import type { RichTextContext } from "../extensions";
import { encoded, REFERENCE, wrongWith } from "./address";

export const ARRIVING = "arriving:"; // the address of an image that is not on the server yet

export type Allows = (feature: string) => boolean;

export function extensionsFor(lookUp: RichTextContext["lookUp"], allows: Allows = () => true): Extensions {
  const levels = ([2, 3, 4] as const).filter((level) => allows(`h${level}`));
  const nearest = (level: number) => levels.filter((allowed) => allowed <= level).at(-1) ?? levels[0];
  const lists = (allows("ul") || allows("ol")) && {};
  const optional: [boolean, () => Extensions][] = [
    [allows("link"), () => [linkOf()]],
    [levels.length > 0, () => [headingOf(levels, nearest)]],
    [allows("code-block"), () => [CodeBlock.extend({ addAttributes: () => ({}), addProseMirrorPlugins: () => [] })]], // it makes code of all that comes from VS Code
    [allows("subscript"), () => [Subscript]],
    [allows("superscript"), () => [Superscript]],
    [allows("table"), () => [Table.extend({ renderHTML: () => ["table", ["tbody", 0]] }), TableRow, TableHeader.extend(spans), TableCell.extend(spans)]],
    [allows("image"), () => [imageOf(lookUp)]],
  ];
  return [
    kit.configure({
      heading: false,
      codeBlock: false,
      link: false,
      dropcursor: { color: "var(--accent)", width: 2 },
      bold: allows("bold") && {},
      italic: allows("italic") && {},
      underline: allows("underline") && {},
      strike: allows("strikethrough") && {},
      code: allows("code") && {},
      bulletList: allows("ul") && {},
      orderedList: allows("ol") && {},
      listItem: lists,
      listKeymap: lists,
      blockquote: allows("blockquote") && {},
      horizontalRule: allows("hr") && {},
    }),
    ...optional.flatMap(([isOn, make]) => (isOn ? make() : [])),
  ];
}

// Signs that make what is between them bold, italic or struck through while somebody types. As in Markdown, they stand right
// beside a word, or "4 * 5 m and 3 * 4 m" would lose both of them.
const SIGNS: Record<string, string[]> = { bold: ["\\*\\*", "__"], italic: ["\\*", "_"], strike: ["~~"] };
const between = (sign: string) => {
  const other = `[^\\s${sign.at(-1)}]`;
  return new RegExp(`(?:^|\\s)(${sign}(${other}(?:[^${sign.at(-1)}]*${other})?)${sign})$`);
};
const kit = StarterKit.extend({
  addExtensions() {
    const ours = (made: AnyExtension) => {
      if (made.name === "orderedList") return made.extend({ addProseMirrorPlugins: () => [] }); // it takes the J of a pasted "J. Smith" for a number
      if (!(made.name in SIGNS)) return made;
      return made.extend({ addInputRules(this: any) { return SIGNS[made.name].map((sign) => markInputRule({ find: between(sign), type: this.type })); } });
    };
    return this.parent!().map(ours);
  },
});

// The site shows neither the width nor the alignment of a cell.
const spans = { addAttributes: () => ({ colspan: { default: 1 }, rowspan: { default: 1 } }) };

const linkOf = () =>
  Link.extend({ addAttributes: () => ({ href: { default: null, parseHTML: (a) => encoded(a.getAttribute("href")!) }, title: { default: null } }) }).configure({
    autolink: false,
    openOnClick: false,
    defaultProtocol: "https",
    HTMLAttributes: { target: null, rel: null },
    isAllowedUri: (url, { defaultValidate }) => REFERENCE.test(url) || (!!defaultValidate(url) && !wrongWith(encoded(url))),
  });

// The title of the page is its first heading.
const headingOf = (levels: (2 | 3 | 4)[], nearest: (level: number) => number) =>
  Heading.extend({
    parseHTML: () => ["h1", "h2", "h3", "h4", "h5", "h6"].map((tag, i) => ({ tag, attrs: { level: nearest(Math.min(4, Math.max(2, i + 1))) } })),
  }).configure({ levels });

const imageOf = (lookUp: RichTextContext["lookUp"]) =>
  Image.extend({
    parseHTML: () => [{ tag: "img[src]:not([src^='data:'], [src^='file:'])" }], // the site shows neither
    addAttributes: () => ({ src: { default: null }, alt: { default: null }, width: { default: null }, height: { default: null } }),
    addNodeView: () => ({ node }) => {
      const dom = document.createElement("img");
      dom.onerror = () => dom.removeAttribute("src"); // or one of another website cannot be seen here at all
      let shown = "";
      let own: number | undefined; // the width of an SVG
      const show = ({ src, alt, width }: Doc["attrs"]) => {
        dom.alt = alt ?? "";
        const widen = () => (width || own ? dom.setAttribute("width", width || own) : dom.removeAttribute("width")); // as on the site, also 50%
        widen();
        if (src === shown) return;
        shown = src;
        void lookUp(src).then((found) => {
          if (shown !== src) return;
          dom.classList.toggle("is-gone", !found);
          dom.title = found ? found.title : "This image was deleted";
          dom.classList.toggle("is-drawing", !!found?.width);
          own = found?.width;
          widen();
          if (found?.url) dom.src = found.url;
          else dom.removeAttribute("src");
        });
      };
      show(node.attrs);
      return { dom, update: (next) => next.type === node.type && (show(next.attrs), true) };
    },
  }).configure({ inline: true });

const BLOCK = "p, h1, h2, h3, h4, h5, h6, ul, ol, table, blockquote, pre, hr";

function firstBlock(box: Element): Element | undefined {
  const first = [...box.childNodes].find((node) => node instanceof Element || node.textContent!.trim());
  if (!(first instanceof Element)) return undefined;
  return first.matches(BLOCK) ? first : firstBlock(first);
}

// parse makes each cell a paragraph where tables are not allowed, or its words would stick to the next. An item that
// begins with a list or a heading gets the empty line that write leaves out, or the editor would take the list apart.
function parse(html: string, allows: Allows): HTMLElement {
  const { body } = new DOMParser().parseFromString(`<body>${html}`, "text/html");
  for (const item of body.querySelectorAll("li")) if (firstBlock(item)?.matches(":not(p)")) item.prepend(document.createElement("p"));
  if (allows("table")) return body;
  for (const cell of body.querySelectorAll("td, th")) {
    const box = document.createElement("div");
    box.append(...cell.childNodes);
    cell.replaceWith(box);
  }
  return body;
}

// paragraphs makes HTML of a plain text, which is in the field when it was a text field before. The function of this
// name in core/richtext does the same for the site.
function paragraphs(text: string): string {
  if (/<\/?[a-z][a-z0-9]*[\s/>]/i.test(text)) return text;
  const html = text.trim().replaceAll("\r\n", "\n").replace(/&(?!#?\w+;)/g, "&amp;").replaceAll("<", "&lt;").replace(/\n\s*\n/g, "</p><p>").replaceAll("\n", "<br>");
  return `<p>${html}</p>`;
}

// textsOf returns the texts outside of code, where a browser makes one space of many.
function* textsOf(body: HTMLElement): Generator<CharacterData> {
  const texts = document.createTreeWalker(body, NodeFilter.SHOW_TEXT);
  while (texts.nextNode()) if (!texts.currentNode.parentElement!.closest("pre")) yield texts.currentNode as CharacterData;
}

// isEdge reports whether there is nothing else in the block on this side of a line break. A browser shows no space there.
function isEdge(br: Element, side: "nextSibling" | "previousSibling"): boolean {
  let at: Node = br;
  for (;;) {
    let beside = at[side];
    while (beside instanceof Text && !/[^ \t\r\n\f]/.test(beside.data)) beside = beside[side];
    if (beside) return beside instanceof Element && beside.matches(BLOCK);
    if (at.parentElement!.matches("body, div, p, li, td, th, h1, h2, h3, h4, h5, h6, blockquote")) return true;
    at = at.parentElement!;
  }
}

// lastBreaks finds the line breaks that end a block. A browser shows no line behind them, the editor does.
const lastBreaks = (body: HTMLElement) => [...body.querySelectorAll("br:not(pre *)")].filter((br) => isEdge(br, "nextSibling"));

// read makes the editor show what the site shows. A line break in the source is a space, also between two tags, where Tiptap
// would throw it away. In code it stays one.
export function read(html: string, allows: Allows): string {
  const body = parse(paragraphs(html), allows);
  for (const br of lastBreaks(body)) {
    if (isEdge(br, "previousSibling") && !br.closest("p, h1, h2, h3, h4, h5, h6")) br.replaceWith(document.createElement("p")); // an empty line
    else br.remove();
  }
  if (allows("code-block"))
    for (const code of body.querySelectorAll("pre")) {
      for (const br of code.querySelectorAll("br")) br.replaceWith("\n");
      code.replaceChildren(`\n${code.textContent}`); // a browser leaves out the first one
    }
  for (const text of textsOf(body)) text.data = text.data.replace(/[ \t\r\n\f]+/g, " ");
  return body.innerHTML;
}

// withLinks makes links of the addresses in what comes from another program.
export function withLinks(slice: Slice, schema: Schema): Slice {
  const { link } = schema.marks;
  if (!link) return slice;
  const change = (all: Fragment): Fragment => {
    const nodes: Doc[] = [];
    all.forEach((node) => {
      if (!node.isText) return void nodes.push(node.type.spec.code ? node : node.copy(change(node.content)));
      let at = 0;
      const isFree = !node.marks.some(({ type }) => type === link || type.spec.code);
      for (const { start, end, href } of isFree ? find(node.text!, { defaultProtocol: "https" }) : []) {
        if (!/^(https?|mailto):/.test(href)) continue;
        if (start > at) nodes.push(node.cut(at, start));
        nodes.push(node.cut(start, end).mark(link.create({ href }).addToSet(node.marks)));
        at = end;
      }
      if (at < node.text!.length) nodes.push(at ? node.cut(at) : node);
    });
    return Fragment.from(nodes);
  };
  return new Slice(change(slice.content), slice.openStart, slice.openEnd);
}

// piece makes content of HTML that goes into a text. The spaces of " and " count, those around blocks do not.
export function piece(html: string, schema: Schema, allows: Allows): Fragment {
  const contentOf = (html: string, preserveWhitespace: boolean) => Parser.fromSchema(schema).parseSlice(parse(html, allows), { preserveWhitespace }).content;
  const content = contentOf(html, false);
  return content.content.some((node) => node.isBlock) ? content : contentOf(`<span>${html.replace(/[ \t\r\n\f]+/g, " ")}</span>`, true);
}

const written = new WeakMap<Doc, string>(); // an unchanged block stays the same object

// write returns the shortest HTML: no <p> in an item or a cell that has only one.
export function write(doc: Doc): string {
  const blocks = [...doc.children];
  while (blocks.at(-1)?.type.name === "paragraph" && blocks.at(-1)!.childCount === 0) blocks.pop();
  for (const block of blocks) if (!written.has(block)) written.set(block, writeBlock(block));
  return blocks.map((block) => written.get(block)).join("");
}

function writeBlock(block: Doc): string {
  const { body } = document.implementation.createHTMLDocument();
  body.append(DOMSerializer.fromSchema(block.type.schema).serializeNode(block, { document: body.ownerDocument }));
  for (const image of body.querySelectorAll(`img[src^="${ARRIVING}"]`)) image.remove();
  for (const br of lastBreaks(body)) br.after(br.cloneNode());
  for (const text of textsOf(body)) text.data = text.data.replace(/ {2,}/g, (run) => "\u00a0".repeat(run.length - 1) + " ");
  for (const line of body.querySelectorAll("li > p:first-child:empty")) if (line.nextElementSibling?.matches(":not(p)")) line.remove();
  for (const box of body.querySelectorAll("li, td, th")) {
    const paragraphs = [...box.children].filter((child) => child.localName === "p");
    if (paragraphs.length === 1 && paragraphs[0] === box.firstChild) paragraphs[0].replaceWith(...paragraphs[0].childNodes);
  }
  for (const table of body.querySelectorAll("table")) {
    for (const cell of table.querySelectorAll("th, td")) {
      for (const name of ["colspan", "rowspan"]) if (cell.getAttribute(name) === "1") cell.removeAttribute(name);
    }
    const [first] = table.rows;
    if ([...first.cells].every((cell) => cell.localName === "th")) table.createTHead().append(first);
  }
  for (const p of body.querySelectorAll("p")) {
    if (!p.querySelector("img, br") && !/[^ \t]/.test(p.textContent!)) p.replaceChildren(document.createElement("br")); // or it has no height on the site
  }
  return body.innerHTML;
}

// clean undoes what Word, Google Docs and websites do in their own way: lists made of paragraphs, and headings that are
// bold, links that are underlined and texts that are a little bolder by their style. upload takes the images that are
// written into the HTML, and returns their address.
export function clean(html: string, allows: Allows, upload?: (file: File) => string): string {
  const body = parse(html.includes("mso-list:") ? wordLists(html) : html, allows);
  for (const sheet of body.querySelectorAll("style")) sheet.remove(); // ProseMirror would apply it
  for (const el of body.querySelectorAll<HTMLElement>("[style]")) {
    if (el.closest("h1, h2, h3, h4, h5, h6, th") || el.style.fontWeight === "500") el.style.fontWeight = "";
    if (el.closest("a")) el.style.textDecoration = "";
  }
  if (upload && allows("image"))
    for (const image of body.querySelectorAll<HTMLImageElement>("img[src^='data:image/']")) {
      const [, type, data] = /^data:(image\/\w+);base64,(.+)$/s.exec(image.src) ?? [];
      if (data) image.src = upload(new File([Uint8Array.from(atob(data), (c) => c.charCodeAt(0))], image.alt || "Pasted image", { type }));
    }
  return body.innerHTML;
}

function wordLists(html: string): string {
  const { body } = new DOMParser().parseFromString(html, "text/html");
  let list: Element | null = null;
  for (const p of body.querySelectorAll("p[style*='mso-list:']")) {
    const bullet = p.querySelector("[style*='mso-list:Ignore' i]");
    const number = /^\W*\w+[.)]/.exec(bullet?.textContent ?? "")?.[0] ?? "";
    const tag = number ? "ol" : "ul";
    bullet?.remove();
    let level = Number(/level(\d)/.exec(p.getAttribute("style")!)?.[1] ?? 1);
    if (!list || p.previousElementSibling !== list || (level === 1 && list.localName !== tag)) {
      p.before((list = document.createElement(tag)));
      const start = Number(/\d+/.exec(number)?.[0] ?? 1);
      if (level === 1 && start > 1) list.setAttribute("start", String(start)); // it goes on behind other text
    }
    let box: Element = list;
    for (; level > 1 && box.lastElementChild; level--) {
      const item: Element = box.lastElementChild;
      box = item.lastElementChild?.matches("ul,ol") ? item.lastElementChild : item.appendChild(document.createElement(tag));
    }
    const item = box.appendChild(document.createElement("li"));
    item.append(...p.childNodes);
    p.remove();
  }
  return body.innerHTML;
}
