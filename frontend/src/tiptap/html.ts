// What a rich text can hold, and the HTML that is stored for it.

import type { Extensions } from "@tiptap/core";
import { CodeBlock } from "@tiptap/extension-code-block";
import { Heading } from "@tiptap/extension-heading";
import { Image } from "@tiptap/extension-image";
import { Link } from "@tiptap/extension-link";
import { Subscript } from "@tiptap/extension-subscript";
import { Superscript } from "@tiptap/extension-superscript";
import { Table, TableCell, TableHeader, TableRow } from "@tiptap/extension-table";
import { StarterKit } from "@tiptap/starter-kit";
import { DOMSerializer, DOMParser as Parser, type Fragment, type Node as Doc, type Schema } from "@tiptap/pm/model";
import type { RichTextContext } from "../extensions";

const REFERENCE = /^(page|document|image):\d/;

export function extensionsFor(lookUp: RichTextContext["lookUp"]): Extensions {
  return [
    StarterKit.configure({
      heading: false,
      codeBlock: false,
      dropcursor: { color: "var(--accent)", width: 2 },
      link: false,
    }),
    Link.extend({ addAttributes: () => ({ href: { default: null }, title: { default: null } }) }).configure({
      autolink: false,
      openOnClick: false,
      defaultProtocol: "https",
      HTMLAttributes: { target: null, rel: null },
      isAllowedUri: (url, { defaultValidate }) => REFERENCE.test(url) || !!defaultValidate(url),
    }),
    // The title of the page is its first heading.
    Heading.extend({
      parseHTML: () => ["h1", "h2", "h3", "h4", "h5", "h6"].map((tag, i) => ({ tag, attrs: { level: Math.min(4, Math.max(2, i + 1)) } })),
    }).configure({ levels: [2, 3, 4] }),
    CodeBlock.extend({ addAttributes: () => ({}) }),
    Subscript,
    Superscript,
    Table.extend({ renderHTML: () => ["table", ["tbody", 0]] }),
    TableRow,
    TableHeader,
    TableCell,
    Image.extend({
      addAttributes: () => ({ src: { default: null }, alt: { default: null }, width: { default: null }, height: { default: null } }),
      addNodeView: () => ({ node }) => {
        const dom = document.createElement("img");
        let shown = "";
        const show = ({ src, alt }: Doc["attrs"]) => {
          dom.alt = alt ?? "";
          if (src === shown) return;
          shown = src;
          void lookUp(src).then((found) => {
            if (shown !== src) return;
            dom.classList.toggle("is-gone", !found);
            dom.title = found ? found.title : "This image was deleted";
            if (found?.url) dom.src = found.url;
            else dom.removeAttribute("src");
          });
        };
        show(node.attrs);
        return { dom, update: (next) => next.type === node.type && (show(next.attrs), true) };
      },
    }).configure({ inline: true }),
  ];
}

// read drops the line breaks at the end of blocks. A browser does not show them, the editor would.
export function read(html: string): string {
  const { body } = new DOMParser().parseFromString(html, "text/html");
  for (const br of body.querySelectorAll("br")) if (!br.nextSibling && br.parentElement!.matches("body, p, li, td, th, h1, h2, h3, h4, h5, h6")) br.remove();
  return body.innerHTML;
}

// piece makes content of HTML that goes into a text. The spaces of " and " count, those around blocks do not.
export function piece(html: string, schema: Schema): Fragment {
  const parse = (html: string, preserveWhitespace: boolean) => {
    const { body } = new DOMParser().parseFromString(`<body>${html}`, "text/html");
    return Parser.fromSchema(schema).parseSlice(body, { preserveWhitespace }).content;
  };
  const content = parse(html, false);
  return content.content.some((node) => node.isBlock) ? content : parse(`<span>${html.replace(/[ \t\r\n\f]+/g, " ")}</span>`, true);
}

// write returns the shortest HTML: no <p> in an item or a cell that has only one.
export function write(doc: Doc): string {
  const { body } = document.implementation.createHTMLDocument();
  body.append(DOMSerializer.fromSchema(doc.type.schema).serializeFragment(doc.content, { document: body.ownerDocument }));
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
  while (body.lastChild instanceof HTMLParagraphElement && !body.lastChild.hasChildNodes()) body.lastChild.remove();
  // An empty line would have no height on the site.
  for (const p of body.querySelectorAll("p:empty")) p.append(document.createElement("br"));
  return body.innerHTML;
}

// clean undoes what Word and Google Docs do in their own way: lists made of paragraphs, underlined links.
export function clean(html: string): string {
  return (html.includes("mso-list:") ? wordLists(html) : html).replace(/<a\b[^]*?<\/a>/gi, (link) => link.replace(/text-decoration:\s*underline/g, ""));
}

function wordLists(html: string): string {
  const { body } = new DOMParser().parseFromString(html, "text/html");
  let list: Element | null = null;
  for (const p of body.querySelectorAll("p[style*='mso-list:']")) {
    const bullet = p.querySelector("[style*='mso-list:Ignore' i]");
    const tag = /^\W*\w+[.)]/.test(bullet?.textContent ?? "") ? "ol" : "ul";
    bullet?.remove();
    let level = Number(/level(\d)/.exec(p.getAttribute("style")!)?.[1] ?? 1);
    if (!list || p.previousElementSibling !== list || (level === 1 && list.localName !== tag)) p.before((list = document.createElement(tag)));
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
