// Rich text editor: a contenteditable element, a toolbar and a source view.

import { useEffect, useRef, useState } from "react";
import type { MouseEvent } from "react";
import { BoldIcon, CodeIcon, EraserIcon, HeadingIcon, ItalicIcon, LinkIcon, ListIcon } from "../icons";
import { IconAction } from "../ui";
import { RichTextActions } from "../extension-actions";
import type { RichText } from "../extensions";

// keepSelection stops a toolbar button from taking the focus, and the selection with it.
const keepSelection = (e: MouseEvent<HTMLButtonElement>) => e.preventDefault();

// Elements that "Clear formatting" keeps, and those it turns into paragraphs. All others,
// links included, are unwrapped.
const KEPT = new Set(["IMG", "VIDEO", "IFRAME", "AUDIO", "HR", "BR"]);
const BLOCKS = new Set([
  "ADDRESS", "ARTICLE", "ASIDE", "BLOCKQUOTE", "DD", "DIV", "DL", "DT", "FIELDSET",
  "FIGCAPTION", "FIGURE", "FOOTER", "H1", "H2", "H3", "H4", "H5", "H6", "HEADER", "LI",
  "MAIN", "NAV", "OL", "P", "PRE", "SECTION", "TABLE", "TBODY", "TD", "TFOOT", "TH",
  "THEAD", "TR", "UL",
]);

function clearAll(root: HTMLElement): string {
  const out: string[] = [];
  let buffer = "";
  const flush = () => {
    const text = buffer.replace(/\s+/g, " ").trim();
    if (text) out.push(`<p>${text}</p>`);
    buffer = "";
  };
  const escape = (text: string) => text.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  const walk = (node: Node) => {
    for (const child of Array.from(node.childNodes)) {
      if (child.nodeType === Node.TEXT_NODE) {
        buffer += escape(child.nodeValue ?? "");
        continue;
      }
      if (!(child instanceof HTMLElement)) continue;
      if (KEPT.has(child.tagName)) {
        buffer += child.outerHTML;
        continue;
      }
      const block = BLOCKS.has(child.tagName);
      if (block) flush();
      walk(child);
      if (block) flush();
    }
  };
  walk(root);
  flush();
  return out.join("");
}

// caretOffset is a caret position as a number of characters, which survives a rebuild of
// the markup.
function caretOffset(root: HTMLElement, node: Node, offset: number): number {
  const range = document.createRange();
  range.selectNodeContents(root);
  range.setEnd(node, offset);
  return range.toString().length;
}

// caretAt puts the caret at a character offset, or at the end when the text is shorter.
function caretAt(root: HTMLElement, offset: number) {
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  const range = document.createRange();
  let seen = 0;
  for (let node = walker.nextNode(); node; node = walker.nextNode()) {
    const length = (node as Text).length;
    if (offset <= seen + length) {
      range.setStart(node, Math.max(0, offset - seen));
      range.collapse(true);
      const selection = window.getSelection();
      selection?.removeAllRanges();
      selection?.addRange(range);
      return;
    }
    seen += length;
  }
  range.selectNodeContents(root);
  range.collapse(false);
  const selection = window.getSelection();
  selection?.removeAllRanges();
  selection?.addRange(range);
}

export function RichTextEditor({ html, onChange, name = "" }: { html: string; onChange: (html: string) => void; name?: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [sourceMode, setSourceMode] = useState(false);
  const [source, setSource] = useState(html);

  // The value can arrive after mount. While the editor has the focus it is left alone, so
  // that typing is not overwritten.
  useEffect(() => {
    const el = ref.current;
    if (!el || document.activeElement === el) return;
    if (!sourceMode && el.innerHTML !== html) el.innerHTML = html;
  }, [html, sourceMode]);

  const exec = (cmd: string, arg?: string) => {
    ref.current?.focus();
    document.execCommand(cmd, false, arg);
    if (ref.current) onChange(ref.current.innerHTML);
  };

  const toggleSource = () => {
    if (!sourceMode) {
      setSource(ref.current?.innerHTML ?? html);
      setSourceMode(true);
    } else {
      if (ref.current) ref.current.innerHTML = source;
      setSourceMode(false);
      onChange(source);
    }
  };

  // What a registered action is given, read again for each call.
  const build = (): RichText => ({
    name,
    html: ref.current?.innerHTML ?? html,
    selection: window.getSelection()?.toString() ?? "",
    setHTML: (value) => {
      if (ref.current) ref.current.innerHTML = value;
      onChange(value);
    },
    insert: (value) => exec("insertHTML", value),
  });

  return (
    <div className="mt-1 overflow-hidden rounded-lg border border-border bg-field">
      <div className="editor-toolbar flex flex-wrap items-center gap-1.5 border-b border-separator bg-surface-secondary px-2 py-1.5">
        <IconAction label="Bold" icon={<BoldIcon className="size-4" />} onPress={() => exec("bold")} onMouseDown={keepSelection} />
        <IconAction label="Italic" icon={<ItalicIcon className="size-4" />} onPress={() => exec("italic")} onMouseDown={keepSelection} />
        <IconAction label="Heading" icon={<HeadingIcon className="size-4" />} onPress={() => exec("formatBlock", "h2")} onMouseDown={keepSelection} />
        <IconAction label="Bulleted list" icon={<ListIcon className="size-4" />} onPress={() => exec("insertUnorderedList")} onMouseDown={keepSelection} />
        <IconAction
          label="Insert link"
          icon={<LinkIcon className="size-4" />}
          onPress={() => {
            const url = window.prompt("Link URL");
            if (url) exec("createLink", url);
          }}
          onMouseDown={keepSelection}
        />
        <IconAction
          label="Clear formatting"
          icon={<EraserIcon className="size-4" />}
          onPress={() => {
            const el = ref.current;
            if (!el) return;
            const selection = window.getSelection();
            const anchor =
              selection?.anchorNode && el.contains(selection.anchorNode)
                ? caretOffset(el, selection.anchorNode, selection.anchorOffset)
                : null;
            const cleared = clearAll(el);
            el.innerHTML = cleared;
            onChange(cleared);
            el.focus();
            if (anchor !== null) caretAt(el, anchor);
          }}
          onMouseDown={keepSelection}
        />
        <span className="flex-1 max-sm:hidden" />
        <RichTextActions build={build} />
        <IconAction
          label={sourceMode ? "Back to text view" : "View source"}
          icon={<CodeIcon className="size-4" />}
          active={sourceMode}
          onPress={toggleSource}
          onMouseDown={keepSelection}
        />
      </div>
      <div
        ref={ref}
        contentEditable
        suppressContentEditableWarning
        data-placeholder="Write the content…"
        className={`editor-surface p-3 text-base outline-none sm:text-sm ${sourceMode ? "hidden" : "min-h-36"}`}
        onInput={() => {
          if (ref.current) onChange(ref.current.innerHTML);
        }}
      />
      {sourceMode && (
        <textarea
          className="min-h-36 w-full resize-y bg-field p-3 font-mono text-base text-foreground outline-none sm:text-xs"
          value={source}
          onChange={(e) => {
            setSource(e.target.value);
            onChange(e.target.value);
          }}
        />
      )}
    </div>
  );
}
