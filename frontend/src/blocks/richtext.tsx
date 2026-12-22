// Rich text editor: a contenteditable element, a toolbar and a source view.

import { createContext, useContext, useEffect, useRef, useState } from "react";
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

// caretOffset is a caret position in characters, which survives a rebuild of the markup.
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

function selectedIn(root: HTMLElement | null): Range | null {
  const s = window.getSelection();
  return s?.anchorNode && root?.contains(s.anchorNode) ? s.getRangeAt(0).cloneRange() : null;
}

// linkTarget completes an address typed without https:// or mailto:.
function linkTarget(typed: string): string {
  const url = typed.trim();
  if (/^[^\s/@]+@[^\s/@]+$/.test(url)) return `mailto:${url}`;
  return /^[\w-]+(\.[\w-]+)+([/?#:]|$)/.test(url) ? `https://${url}` : url;
}

function wrapTypedLine(root: HTMLElement) {
  let line = window.getSelection()?.anchorNode;
  while (line && line.parentNode !== root) line = line.parentNode;
  if (line && !BLOCKS.has(line.nodeName) && !KEPT.has(line.nodeName)) document.execCommand("formatBlock", false, "p");
}

// toggleList repairs what Chrome does: it moves the caret, and puts the list in a paragraph.
function toggleList(root: HTMLElement) {
  const s = window.getSelection();
  if (!s) return;
  const { anchorOffset: caret, isCollapsed } = s;
  const line = s.anchorNode?.nodeValue;
  document.execCommand("insertUnorderedList");
  const { anchorNode, anchorOffset, focusNode, focusOffset } = s;
  root.querySelectorAll("p > ul").forEach((list) => list.parentElement?.replaceWith(...list.parentElement.childNodes));
  if (!(anchorNode instanceof Text) || !focusNode) return;
  if (isCollapsed && line === anchorNode.nodeValue) s.collapse(anchorNode, caret);
  else s.setBaseAndExtent(anchorNode, anchorOffset, focusNode, focusOffset);
}

// Around a field that cannot be edited. A disabled fieldset does not stop contentEditable.
export const ReadOnly = createContext(false);

type Props = { html: string; onChange: (html: string) => void; label: string; name?: string };

export function RichTextEditor({ html, onChange, label, name = "" }: Props) {
  const ref = useRef<HTMLDivElement>(null);
  const sourceBox = useRef<HTMLTextAreaElement>(null);
  const readOnly = useContext(ReadOnly);
  const [sourceMode, setSourceMode] = useState(false);
  const [source, setSource] = useState(html);

  // While the editor has the focus it is left alone, so that typing is not overwritten.
  useEffect(() => {
    const el = ref.current;
    if (!el || document.activeElement === el) return;
    if (!sourceMode && el.innerHTML !== html) el.innerHTML = html;
    document.execCommand("defaultParagraphSeparator", false, "p");
  }, [html, sourceMode]);

  useEffect(() => sourceBox.current?.setSelectionRange(sourceBox.current.value.length, sourceBox.current.value.length), [sourceMode]);

  const write = (value: string) => {
    if (ref.current) ref.current.innerHTML = value;
    if (sourceBox.current) sourceBox.current.value = value;
    setSource(value);
    onChange(value);
  };

  const exec = (cmd: string, arg?: string) => {
    ref.current?.focus();
    document.execCommand(cmd, false, arg);
    if (ref.current) onChange(ref.current.innerHTML);
  };

  const makeList = () => {
    const el = ref.current;
    if (!el) return;
    el.focus();
    toggleList(el);
    onChange(el.innerHTML);
  };

  const toggleSource = () => {
    if (!sourceMode) {
      setSource(ref.current?.innerHTML ?? html);
    } else {
      write(source);
    }
    setSourceMode(!sourceMode);
  };

  // What a registered action is given. It keeps the selection, which a dialog takes away.
  const build = (): RichText => {
    const area = sourceBox.current;
    const range = selectedIn(ref.current);
    return {
      name,
      html: area?.value ?? ref.current?.innerHTML ?? html,
      selection: area ? area.value.slice(area.selectionStart, area.selectionEnd) : String(range ?? ""),
      setHTML: write,
      insert: (value) => {
        if (sourceBox.current) {
          sourceBox.current.setRangeText(value, sourceBox.current.selectionStart, sourceBox.current.selectionEnd, "end");
          write(sourceBox.current.value);
          return;
        }
        const lost = range && !selectedIn(ref.current); // focus() makes a new one
        ref.current?.focus();
        if (lost) window.getSelection()?.setBaseAndExtent(range.startContainer, range.startOffset, range.endContainer, range.endOffset);
        exec("insertHTML", value);
      },
    };
  };

  return (
    <div className="mt-1 overflow-hidden rounded-lg border border-border bg-field">
      <div className="editor-toolbar flex flex-wrap items-center gap-1.5 border-b border-separator bg-surface-secondary px-2 py-1.5">
        <IconAction label="Bold" icon={<BoldIcon className="size-4" />} onPress={() => exec("bold")} isDisabled={sourceMode} onMouseDown={keepSelection} />
        <IconAction label="Italic" icon={<ItalicIcon className="size-4" />} onPress={() => exec("italic")} isDisabled={sourceMode} onMouseDown={keepSelection} />
        <IconAction label="Heading" icon={<HeadingIcon className="size-4" />} onPress={() => exec("formatBlock", "h2")} isDisabled={sourceMode} onMouseDown={keepSelection} />
        <IconAction label="Bulleted list" icon={<ListIcon className="size-4" />} onPress={makeList} isDisabled={sourceMode} onMouseDown={keepSelection} />
        <IconAction
          label="Insert link"
          isDisabled={sourceMode}
          icon={<LinkIcon className="size-4" />}
          onPress={() => {
            const url = linkTarget(window.prompt("Link URL") ?? "");
            if (url) exec("createLink", url);
          }}
          onMouseDown={keepSelection}
        />
        <IconAction
          label="Clear formatting"
          isDisabled={sourceMode}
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
        contentEditable={!readOnly}
        suppressContentEditableWarning
        role="textbox"
        aria-multiline="true"
        aria-readonly={readOnly}
        aria-label={label}
        data-placeholder="Write the content…"
        className={`editor-surface p-3 text-base outline-none sm:text-sm ${sourceMode ? "hidden" : "min-h-36"}`}
        onInput={() => {
          if (!ref.current) return;
          wrapTypedLine(ref.current);
          onChange(ref.current.innerHTML);
        }}
      />
      {sourceMode && (
        <textarea
          ref={sourceBox}
          aria-label={label}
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
