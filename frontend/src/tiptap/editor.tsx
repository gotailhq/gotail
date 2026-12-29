// The built-in rich text editor: Tiptap, with the admin's buttons.

import { useCallback, useEffect, useLayoutEffect, useRef, useState, useSyncExternalStore, type KeyboardEvent, type MouseEvent, type ReactNode } from "react";
import { Button, Dropdown, Label, Toolbar as ToolbarRoot } from "@heroui/react";
import type { ChainedCommands, Editor } from "@tiptap/core";
import type { Node as Doc } from "@tiptap/pm/model";
import { NodeSelection } from "@tiptap/pm/state";
import type { RichTextContext, RichTextEditorSpec } from "../extensions";
import { count } from "../format";
import {
  BoldIcon, ChevronsRightIcon, CodeIcon, EraserIcon, ExternalLinkIcon, ImageIcon, ItalicIcon, LinkIcon, ListIcon, NumberedListIcon, PencilIcon,
  QuoteIcon, RedoIcon, RuleIcon, StrikeIcon, TableIcon, TrashIcon, UnderlineIcon, UndoIcon,
} from "../icons";
import { ExternalIcon, IconAction } from "../buttons";
import { Text } from "./text";

export const editor: RichTextEditorSpec = {
  render(el, ctx) {
    const text = new Text(ctx);
    const unmount = ctx.extras.ui.mount(el, <Frame text={text} />);
    return {
      setValue: (value) => text.setValue(value),
      selection: () => text.selection(),
      insert: (piece) => text.insert(piece),
      destroy: () => {
        unmount();
        text.editor.destroy();
      },
    };
  },
};

type Tool = {
  feature?: string; // it is there when the field offers this
  label: string;
  icon: ReactNode;
  run: (editor: Editor, ctx: RichTextContext) => unknown;
  isOn?: (editor: Editor) => boolean;
  can?: (editor: Editor) => boolean;
};

function tool(feature: string, label: string, icon: ReactNode, step: (chain: ChainedCommands) => ChainedCommands, name?: string, attributes?: object): Tool {
  return {
    feature,
    label,
    icon,
    run: (editor) => step(editor.chain().focus()).run(),
    can: (editor) => step(editor.can().chain()).run(),
    ...(name && { isOn: (editor: Editor) => editor.isActive(name, attributes) }),
  };
}

// inWholeLink changes the link that the caret is in, and leaves it there: what is selected would be gone with the next letter.
function inWholeLink(editor: Editor, step: (chain: ChainedCommands) => ChainedCommands) {
  const { from, to } = editor.state.selection;
  step(editor.chain().focus().extendMarkRange("link")).setTextSelection({ from, to }).run();
}

async function link(editor: Editor, { chooseLink }: RichTextContext) {
  const now = editor.getAttributes("link").href as string | undefined;
  const chosen = await chooseLink(now);
  if (!chosen) return;
  const { href } = chosen;
  if (now || !editor.state.selection.empty) inWholeLink(editor, (chain) => chain.setLink({ href }));
  else editor.chain().focus().insertContent({ type: "text", text: chosen.title || href, marks: [{ type: "link", attrs: { href } }] }).run();
}

async function image(editor: Editor, { chooseImage }: RichTextContext) {
  const chosen = await chooseImage(editor.getAttributes("image").src);
  if (chosen) editor.chain().focus().insertContent({ type: "image", attrs: { src: chosen.src } }).run();
}

const clear = (chain: ChainedCommands) =>
  chain
    .command(({ tr }) => {
      const { empty, from, to, $from } = tr.selection;
      tr.removeMark(empty ? $from.start() : from, empty ? $from.end() : to);
      return true;
    })
    .clearNodes();

const bold = tool("bold", "Bold", <BoldIcon />, (c) => c.toggleBold(), "bold");
const italic = tool("italic", "Italic", <ItalicIcon />, (c) => c.toggleItalic(), "italic");
const [h2, h3, h4] = ([2, 3, 4] as const).map((level) =>
  tool(`h${level}`, `Heading ${level}`, <b className="w-4 text-center text-xs">H{level}</b>, (c) => c.toggleHeading({ level }), "heading", { level })
);
const linkTool: Tool = { feature: "link", label: "Link", icon: <LinkIcon />, run: link, isOn: (editor) => editor.isActive("link"), can: (editor) => editor.can().setLink({ href: "/" }) };

// The most used come first: a narrow field shows only those that fit.
const TOOLS: Tool[][] = [
  [tool("", "Undo", <UndoIcon />, (c) => c.undo()), tool("", "Redo", <RedoIcon />, (c) => c.redo())],
  [h2, h3, h4],
  [bold, italic, linkTool],
  [
    tool("ul", "Bulleted list", <ListIcon />, (c) => c.toggleBulletList(), "bulletList"),
    tool("ol", "Numbered list", <NumberedListIcon />, (c) => c.toggleOrderedList(), "orderedList"),
    tool("blockquote", "Quote", <QuoteIcon />, (c) => c.toggleBlockquote(), "blockquote"),
  ],
  [
    { feature: "image", label: "Image", icon: <ImageIcon />, run: image },
    tool("table", "Table", <TableIcon />, (c) => c.insertTable({ rows: 3, cols: 3, withHeaderRow: true })),
    tool("hr", "Horizontal line", <RuleIcon />, (c) => c.setHorizontalRule()),
  ],
  [
    tool("underline", "Underline", <UnderlineIcon />, (c) => c.toggleUnderline(), "underline"),
    tool("strikethrough", "Strikethrough", <StrikeIcon />, (c) => c.toggleStrike(), "strike"),
    tool("code", "Code", <CodeIcon />, (c) => c.toggleCode(), "code"),
  ],
  [tool("", "Clear formatting", <EraserIcon />, clear)],
];
const BUBBLE: Tool[][] = [[bold, italic], [h2, h3], [linkTool]];

const offered = ({ ctx: { allows } }: Text, groups: Tool[][]) =>
  groups.map((tools) => tools.filter(({ feature }) => !feature || allows(feature))).filter((tools) => tools.length > 0);

const TABLE_TOOLS: [string, string, (chain: ChainedCommands) => ChainedCommands][] = [
  ["+ Row", "Add a row below", (c) => c.addRowAfter()],
  ["+ Column", "Add a column on the right", (c) => c.addColumnAfter()],
  ["− Row", "Delete this row", (c) => c.deleteRow()],
  ["− Column", "Delete this column", (c) => c.deleteColumn()],
  ["Delete table", "Delete table", (c) => c.deleteTable()],
];

const useText = <T extends string | boolean | null>(text: Text, read: () => T) => useSyncExternalStore(text.subscribe, read);

const keepSelection = (e: MouseEvent) => e.preventDefault();

// useStates says whether a tool is on ("1"), off ("0") or of no use at the caret ("x").
function useStates(text: Text, groups: Tool[][]) {
  const { editor } = text;
  const all = groups.flat();
  const states = useText(text, () => all.map((t) => (t.isOn?.(editor) ? "1" : t.can && !t.can(editor) ? "x" : "0")).join(""));
  return (t: Tool) => states[all.indexOf(t)];
}

function Tools({ text, groups, fitting = Infinity, isDisabled = false }: { text: Text; groups: Tool[][]; fitting?: number; isDisabled?: boolean }) {
  const stateOf = useStates(text, groups);
  return groups.flat().map((t, i) => (
    <span key={t.label} className={`inline-flex shrink-0 items-center ${i < fitting ? "" : "invisible"}`}>
      {i > 0 && groups.some(([first]) => first === t) && <span className="mr-[5px] ml-[3px] h-5 w-px bg-separator" />}
      <IconAction
        label={t.label}
        icon={t.icon}
        active={t.isOn && stateOf(t) === "1"}
        isDisabled={isDisabled || stateOf(t) === "x"}
        onMouseDown={keepSelection}
        onPress={() => void t.run(text.editor, text.ctx)}
      />
    </span>
  ));
}

function MoreTools({ text, groups }: { text: Text; groups: Tool[][] }) {
  const stateOf = useStates(text, groups);
  return (
    <Dropdown.Menu aria-label="More tools">
      {groups.map((tools) => (
        <Dropdown.Section
          key={tools[0].label}
          aria-label={tools[0].label}
          selectionMode={tools[0].isOn ? "multiple" : "none"}
          selectedKeys={tools.filter((t) => stateOf(t) === "1").map((t) => t.label)}
          shouldCloseOnSelect
        >
          {tools.map((t) => (
            <Dropdown.Item
              key={t.label}
              id={t.label}
              textValue={t.label}
              isDisabled={stateOf(t) === "x"}
              onAction={() => void t.run(text.editor, text.ctx)}
              className="data-[selected=true]:bg-accent-soft"
            >
              {t.icon}
              <Label>{t.label}</Label>
            </Dropdown.Item>
          ))}
        </Dropdown.Section>
      ))}
    </Dropdown.Menu>
  );
}

// toEnd adds the Home and End keys to the arrows of the toolbar.
function toEnd(e: KeyboardEvent) {
  const bar = (e.target as Element).closest(".rich-text-toolbar");
  if (!bar || (e.key !== "Home" && e.key !== "End")) return;
  e.preventDefault();
  const buttons = [...bar.querySelectorAll<HTMLElement>("button:enabled")].filter((button) => button.checkVisibility({ visibilityProperty: true }));
  buttons.at(e.key === "Home" ? 0 : -1)?.focus();
}

const ARROW = 34;

// Toolbar stays on one line. What does not fit is in a menu, but a phone scrolls the line.
function Toolbar({ text, isDisabled }: { text: Text; isDisabled: boolean }) {
  const { ctx } = text;
  const [groups] = useState(() => offered(text, TOOLS));
  const all = groups.flat();
  const line = useRef<HTMLDivElement>(null);
  const actions = useRef<HTMLSpanElement>(null);
  const [fitting, setFitting] = useState(Infinity);
  useLayoutEffect(() => {
    actions.current!.append(ctx.actions);
    const box = line.current!;
    const look = () => {
      const ends = ([...box.children] as HTMLElement[]).slice(0, all.length).map((button) => button.offsetLeft + button.offsetWidth);
      const fit = (room: number) => ends.filter((end) => end <= room).length;
      setFitting(fit(box.clientWidth) === ends.length ? Infinity : fit(box.clientWidth - ARROW));
    };
    look();
    const watch = new ResizeObserver(look);
    watch.observe(box);
    return () => watch.disconnect();
  }, []);
  const rest = groups.map((tools) => tools.filter((t) => all.indexOf(t) >= fitting)).filter((tools) => tools.length > 0);
  return (
    <ToolbarRoot
      aria-label={`Formatting of ${ctx.label}`}
      className="rich-text-toolbar sticky top-14 z-10 low:static flex w-full items-center gap-0.5 rounded-2xl bg-field p-2 max-sm:overflow-x-auto lg:top-0"
    >
      <div ref={line} className="relative flex gap-0.5 sm:-my-1 sm:min-w-0 sm:flex-1 sm:overflow-hidden sm:py-1">
        <Tools text={text} groups={groups} fitting={fitting} isDisabled={isDisabled} />
        {rest.length > 0 && (
          <span title="More tools" className="absolute right-0 inline-flex">
            <Dropdown>
              <Button size="sm" variant="ghost" className="size-8 min-w-8 rounded-full p-0" aria-label="More tools" isDisabled={isDisabled}>
                <ChevronsRightIcon />
              </Button>
              <Dropdown.Popover placement="bottom end">
                <MoreTools text={text} groups={rest} />
              </Dropdown.Popover>
            </Dropdown>
          </span>
        )}
      </div>
      <span ref={actions} className="contents" />
    </ToolbarRoot>
  );
}

function Frame({ text }: { text: Text }) {
  const { ctx, element } = text;
  const source = useText(text, () => text.source);
  const holder = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => holder.current!.append(element), []);
  useLayoutEffect(() => {
    if (text.wantsKeyboard) (text.area ?? text.editor.view).focus();
    text.wantsKeyboard = false;
  }, [source === null]);
  const open = useCallback((area: HTMLTextAreaElement | null) => {
    text.area = area;
    area?.setSelectionRange(area.value.length, area.value.length);
  }, []); // a new function would be called again after every key
  return (
    <div className="rich-text-frame relative rounded-2xl border bg-field" onKeyDown={toEnd}>
      {!ctx.readOnly && <Toolbar text={text} isDisabled={source !== null} />}
      <div ref={holder} hidden={source !== null} onClick={ctx.readOnly ? (e) => void follow(e, ctx) : undefined} />
      {source !== null && (
        <textarea
          ref={open}
          aria-label={ctx.label}
          spellCheck={false}
          className="block min-h-48 w-full resize-y bg-transparent px-4 pb-4 font-mono text-base text-foreground outline-none sm:text-xs"
          value={source}
          onChange={(e) => text.editSource(e.target.value)}
        />
      )}
      {!ctx.readOnly && source === null && <Bubble text={text} />}
      {!ctx.readOnly && <Footer text={text} />}
    </div>
  );
}

const kindOf = (address: string) => /^(page|document|image):\d/.exec(address)?.[1];

// follow opens a link in a text that somebody may only read. The address of a page is one like page:7.
async function follow(e: MouseEvent, { lookUp, extras }: RichTextContext) {
  const address = (e.target as Element).closest("a")?.getAttribute("href");
  if (!address) return;
  e.preventDefault();
  const found = await lookUp(address);
  if (found?.url) window.open(found.url, "_blank", "noopener");
  else extras.toast("err", found ? `This ${kindOf(address)} cannot be opened.` : `This ${kindOf(address)} was deleted.`);
}

// tableAt words the table that the caret is in.
function tableAt({ state: { selection: { $from } } }: Editor): string {
  const table = Array.from({ length: $from.depth }, (_, i) => $from.node(i + 1)).find((node) => node.type.name === "table");
  if (!table) return "";
  const columns = table.child(0).children.reduce((sum, cell) => sum + cell.attrs.colspan, 0);
  return `Table with ${count(table.childCount, "row")} and ${count(columns, "column")}`;
}

// useSteps says what a key or a button has switched on or off, and what has become of a table. It is quiet while the caret
// moves: then a screen reader reads the text, with its headings and links.
function useSteps(text: Text) {
  useEffect(() => {
    const { editor } = text;
    const tools = offered(text, TOOLS).flat().filter((t) => t.isOn);
    const look = () => ({ doc: editor.state.doc, marks: editor.state.storedMarks, on: tools.map((t) => t.isOn!(editor)), table: tableAt(editor) });
    let was = look();
    return text.subscribe(() => {
      const before = was;
      was = look();
      if (was.doc === before.doc && (was.marks === before.marks || !was.marks)) return; // to move forgets the marks
      const steps = tools.filter((_, i) => was.on[i] !== before.on[i]).map((t) => `${t.label} ${t.isOn!(editor) ? "on" : "off"}`);
      if (was.table !== before.table) steps.push(was.table || "Table deleted");
      if (steps.length > 0) text.say(steps.join(", "));
    });
  }, []);
}

const segments = new Intl.Segmenter(undefined, { granularity: "word" });
const counted = new WeakMap<Doc, number>(); // an unchanged block stays the same object

function wordsIn(doc: Doc): number {
  for (const block of doc.children)
    if (!counted.has(block)) counted.set(block, [...segments.segment(block.textBetween(0, block.content.size, " "))].filter((s) => s.isWordLike).length);
  return doc.children.reduce((sum, block) => sum + counted.get(block)!, 0);
}

function Footer({ text }: { text: Text }) {
  const { editor } = text;
  const isSource = useText(text, () => text.source !== null);
  const inTable = useText(text, () => editor.isActive("table")) && !isSource;
  const uploading = useText(text, () => (text.waitsFor > 0 ? `Uploading ${count(text.waitsFor, "image")}…` : ""));
  const notice = useText(text, () => uploading || (text.hasTakenTab ? "Esc, then Tab leaves the text" : ""));
  const said = useText(text, () => text.said);
  useSteps(text);
  const [words, setWords] = useState(0);
  useEffect(() => {
    let timer = setTimeout(() => setWords(wordsIn(editor.state.doc)));
    const stop = text.subscribe(() => {
      clearTimeout(timer);
      timer = setTimeout(() => setWords(wordsIn(editor.state.doc)), 300);
    });
    return () => {
      stop();
      clearTimeout(timer);
    };
  }, []);
  return (
    <div className="flex min-h-9 flex-wrap items-center gap-1 px-2 pb-1.5 text-xs text-muted">
      {inTable && TABLE_TOOLS.map(([label, title, step]) => <SmallButton key={label} label={label} title={title} onClick={() => step(editor.chain().focus()).run()} />)}
      <span role="status" className="ml-auto">
        {notice}
      </span>
      <span role="status" className="sr-only">
        {said}
      </span>
      {!notice && <span>{count(words, "word")}</span>}
      {text.ctx.allows("html") && <SmallButton label="HTML" title="Edit the HTML" isOn={isSource} isDisabled={uploading !== ""} onClick={(e) => text.toggleSource(e.detail > 0)} />}
    </div>
  );
}

function SmallButton({ label, title, isOn, isDisabled, onClick }: { label: string; title: string; isOn?: boolean; isDisabled?: boolean; onClick: (e: MouseEvent) => void }) {
  return (
    <button
      type="button"
      title={title}
      aria-label={title}
      aria-pressed={isOn}
      disabled={isDisabled}
      onMouseDown={keepSelection}
      onClick={onClick}
      className={`cursor-pointer rounded-full px-2.5 py-1 font-medium focus-visible:outline-2 focus-visible:outline-focus ${isOn ? "bg-accent-soft text-accent-soft-foreground" : "text-foreground hover:bg-surface-secondary"}`}
    >
      {label}
    </button>
  );
}

function whatIsThere(editor: Editor): "" | "text" | "link" | "image" {
  const { selection } = editor.state;
  if (selection instanceof NodeSelection) return selection.node.type.name === "image" ? "image" : "";
  if (!selection.empty) return editor.isActive("codeBlock") || matchMedia("(pointer: coarse)").matches ? "" : "text";
  return editor.isActive("link") ? "link" : "";
}

const GAP = 8;

function Bubble({ text }: { text: Text }) {
  const { editor, element } = text;
  const box = useRef<HTMLDivElement>(null);
  const [isPressed, setPressed] = useState(false);
  const [isActive, setActive] = useState(false);
  const [groups] = useState(() => offered(text, BUBBLE));
  const what = useText(text, () => whatIsThere(editor));
  const isLeaving = useText(text, () => text.isLeaving);
  const place = useText(text, () => `${editor.state.selection.from}-${editor.state.selection.to}`);

  useEffect(() => {
    // A phone keeps its own menu for a selected text. While the mouse selects, a bubble would be in the way.
    const press = () => setPressed(true);
    const release = () => setPressed(false);
    const look = () => setTimeout(() => setActive(editor.isFocused || !!box.current?.contains(document.activeElement)));
    element.addEventListener("pointerdown", press);
    window.addEventListener("pointerup", release);
    document.addEventListener("focusin", look);
    document.addEventListener("focusout", look);
    return () => {
      element.removeEventListener("pointerdown", press);
      window.removeEventListener("pointerup", release);
      document.removeEventListener("focusin", look);
      document.removeEventListener("focusout", look);
    };
  }, []);

  const isShown = isActive && !isPressed && !isLeaving && what !== "" && (what !== "text" || groups.length > 0);
  useLayoutEffect(() => {
    if (!isShown) return;
    const watch = new ResizeObserver(put); // the title of a link comes later
    watch.observe(box.current!);
    return () => watch.disconnect();
  }, [isShown, what, place]);

  function put() {
    if (!box.current) return;
    const { view, state } = editor;
    const { from, to } = state.selection;
    const image = view.nodeDOM(from); // or text already, when somebody types while another image arrives
    const [start, end] = what === "image" && image instanceof Element ? Array(2).fill(image.getBoundingClientRect()) : [view.coordsAtPos(from), view.coordsAtPos(to)];
    const parent = box.current.offsetParent!;
    const frame = parent.getBoundingClientRect();
    const toolbar = parent.querySelector(".rich-text-toolbar")!.getBoundingClientRect();
    const { offsetWidth: width, offsetHeight: height } = box.current;
    const middle = (start.top === end.top ? (start.left + end.right) / 2 : (frame.left + frame.right) / 2) - frame.left;
    const fitsAbove = start.top - height - GAP >= toolbar.bottom;
    const fitsBelow = end.bottom + height + GAP <= window.innerHeight - 72;
    const isAbove = what === "text" ? fitsAbove : fitsAbove && !fitsBelow;
    box.current.style.left = `${Math.max(GAP, Math.min(middle - width / 2, frame.width - width - GAP))}px`;
    box.current.style.top = `${(isAbove ? start.top - height - GAP : end.bottom + GAP) - frame.top}px`;
  }

  if (!isShown) return null;
  return (
    <div ref={box} className="rich-text-bubble absolute z-20 flex w-max max-w-[calc(100%-1rem)] items-center gap-0.5 rounded-2xl border border-border bg-overlay p-1 text-sm shadow-overlay">
      {what === "text" && <Tools text={text} groups={groups} />}
      {what === "link" && <LinkInfo text={text} />}
      {what === "image" && <ImageInfo text={text} />}
    </div>
  );
}

function useFound(text: Text, address: string) {
  const [found, setFound] = useState<Awaited<ReturnType<RichTextContext["lookUp"]>>>();
  useEffect(() => {
    let isOld = false;
    void text.lookUp(address).then((now) => isOld || setFound(now));
    return () => void (isOld = true);
  }, [address]);
  return found;
}

function LinkInfo({ text }: { text: Text }) {
  const { editor, ctx } = text;
  const href = useText(text, () => String(editor.getAttributes("link").href ?? ""));
  const found = useFound(text, href);
  const kind = kindOf(href);
  return (
    <>
      <span className={`min-w-0 truncate pr-1 pl-2.5 ${found === null ? "text-danger-soft-foreground" : ""}`}>
        {found === null ? `This ${kind} was deleted` : (found?.title ?? "…")}
        {found && kind && <span className="ml-1.5 text-xs text-muted">{kind}</span>}
      </span>
      {found?.url && <ExternalIcon label="Open in a new tab" icon={<ExternalLinkIcon />} href={found.url} />}
      <IconAction label="Change link" icon={<PencilIcon />} onMouseDown={keepSelection} onPress={() => void link(editor, ctx)} />
      <IconAction label="Remove link" icon={<TrashIcon />} onMouseDown={keepSelection} onPress={() => inWholeLink(editor, (chain) => chain.unsetLink())} />
    </>
  );
}

function ImageInfo({ text }: { text: Text }) {
  const { editor, ctx } = text;
  const src = useText(text, () => String(editor.getAttributes("image").src ?? ""));
  const alt = useText(text, () => String(editor.getAttributes("image").alt ?? ""));
  const [typed, setTyped] = useState<string | null>(null); // alt comes after the paint, too late for the caret
  const found = useFound(text, src);
  useEffect(() => {
    if (found === undefined) return; // it is still being looked up
    const shown = alt || found?.alt;
    text.say(`${shown ? `Image: ${shown}` : "Image without an alt text"}. The box for its alt text comes after the text.`);
    return () => text.say("");
  }, [found]);
  const change = (next: string) => {
    setTyped(next);
    const { from } = editor.state.selection;
    editor.chain().updateAttributes("image", { alt: next || null }).setNodeSelection(from).run(); // or this box would close
  };
  return (
    <>
      <input
        aria-label="Alt text"
        value={typed ?? alt}
        placeholder={found === null ? "This image was deleted" : found?.alt ? `Alt text: ${found.alt}` : "Alt text: what does it show?"}
        onChange={(e) => change(e.target.value)}
        onBlur={() => setTyped(null)}
        onKeyDown={(e) => {
          if (e.key !== "Enter" && e.key !== "Escape") return;
          e.preventDefault();
          editor.chain().focus().setTextSelection(editor.state.selection.to).run(); // one goes on writing behind the image
        }}
        className="w-72 min-w-0 bg-transparent px-2.5 py-1 outline-none"
      />
      <IconAction label="Change image" icon={<PencilIcon />} onMouseDown={keepSelection} onPress={() => void image(editor, ctx)} />
      <IconAction label="Remove image" icon={<TrashIcon />} onMouseDown={keepSelection} onPress={() => editor.chain().focus().deleteSelection().run()} />
    </>
  );
}
