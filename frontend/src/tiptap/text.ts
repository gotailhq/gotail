// Text is one rich text on the screen: Tiptap's editor, or the HTML of the source view.

import { Editor } from "@tiptap/core";
import type { NodeSelection } from "@tiptap/pm/state";
import type { RichTextContext } from "../extensions";
import { afterPaint } from "../hooks";
import { addressesIn, ARRIVING, clean, extensionsFor, isAddress, piece, read, withLinks, write } from "./html";

const texts = new Set<Text>(); // on the screen

let uploads = 0;
// The images on their way to the server, by the address that they have in the text until then. They can go into another one meanwhile.
const arriving = new Map<string, { title: string; url: string }>();
// The address that an image has got on the server, by the one that it had on its way, or "" for one that the server has refused.
const arrived = new Map<string, string>();

export class Text {
  readonly element = document.createElement("div");
  readonly editor: Editor;
  // The text of the source view, or null while it is closed.
  source: string | null = null;
  area: HTMLTextAreaElement | null = null;
  wantsKeyboard = false; // the view that comes now
  said = ""; // for a screen reader, about what it does not find in the text itself
  // A list or a table has taken the Tab key for itself. After Escape the next one leads out of the text.
  hasTakenTab = false;
  isLeaving = false;
  private files: File[] = []; // of the paste or the drop that is going on
  private isOwn = false; // it comes from a text of this admin
  private value: string;
  // What the editor makes of value. It differs from HTML that somebody has written.
  private written: string;
  private listeners = new Set<() => void>();
  private isWaiting = false;

  constructor(readonly ctx: RichTextContext) {
    this.value = ctx.value;
    this.editor = new Editor({
      element: this.element,
      extensions: extensionsFor(this.lookUp, ctx.allows),
      editable: !ctx.readOnly,
      // They would take the signs out of "4 * 5 m and 3 * 4 m", and a picture out of another text because of what is dropped into this one.
      enablePasteRules: false,
      editorProps: {
        attributes: { class: "rich-text", role: "textbox", "aria-multiline": "true", "aria-label": ctx.label, "aria-readonly": String(ctx.readOnly) },
        handleDOMEvents: {
          keydown: (_, event) => {
            const isTab = event.key === "Tab";
            if (isTab && this.isLeaving) return true; // for the browser, and not for the editor
            if (event.key !== "Shift") this.setTab(this.hasTakenTab, event.key === "Escape");
            if (isTab) setTimeout(() => this.setTab(event.defaultPrevented));
          },
          blur: () => this.setTab(false),
          paste: (_, event) => this.look(event.clipboardData),
          drop: (_, event) => {
            this.look(event.dataTransfer);
            if (this.isOwn && !event.ctrlKey && !event.altKey) this.endMove(); // or it is a copy
          },
        },
        transformPasted: (slice, view) => (this.isOwn || view.dragging ? slice : withLinks(slice, view.state.schema)),
        transformPastedHTML: (html) => {
          if (/<img\b[^>]*\bsrc=["']?file:/i.test(html) && this.files.length === 0) ctx.extras.toast("err", "The images of that text were left out. Copy each of them by itself, or drop their files here.");
          return clean(html, ctx.allows, this.files.length === 0 ? (file) => this.upload(file) : undefined);
        },
        handleDrop: (view, event, _, isMove) => !isMove && this.take(view.posAtCoords({ left: event.clientX, top: event.clientY })?.pos),
        handlePaste: (_, event) => this.take() || this.link(event.clipboardData?.getData("text/plain").trim() ?? ""),
      },
      onTransaction: ({ transaction }) => {
        if (transaction.docChanged) this.settle();
        this.tellSoon();
      },
      onUpdate: () => {
        const next = write(this.editor.state.doc);
        if (next === this.written) return;
        this.written = next;
        this.send(next);
      },
    });
    this.fill(ctx.value).setMeta("addToHistory", false).setTextSelection(0).run();
    this.written = write(this.editor.state.doc);
    texts.add(this);
    this.editor.on("destroy", () => texts.delete(this));
  }

  private fill(value: string) {
    return this.editor.chain().setContent(read(value, this.editor.schema, this.ctx.allows), { emitUpdate: false });
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  private send(value: string) {
    this.value = value;
    this.ctx.onChange(value);
  }

  say(words: string) {
    this.said = words;
    this.tell();
  }

  private setTab(hasTaken: boolean, isLeaving = false) {
    if (hasTaken === this.hasTakenTab && isLeaving === this.isLeaving) return;
    [this.hasTakenTab, this.isLeaving] = [hasTaken, isLeaving];
    this.tell();
  }

  private tell() {
    for (const listener of this.listeners) listener();
  }

  // The buttons follow when the letter is on the screen, and do not make it wait.
  private tellSoon() {
    if (this.isWaiting) return;
    this.isWaiting = true;
    afterPaint(() => {
      this.isWaiting = false;
      this.tell();
    });
  }

  private look(data: DataTransfer | null) {
    this.files = filesOf(data);
    this.isOwn = !!data?.getData("text/html").includes("data-pm-slice");
  }

  // endMove takes what is dropped here out of the text that it comes from, which knows nothing of the drop.
  private endMove() {
    const other = [...texts].find((text) => text !== this && !text.ctx.readOnly && text.editor.view.dragging);
    if (!other) return;
    const { doc } = this.editor.state;
    const { node } = other.editor.view.dragging as { node?: NodeSelection }; // an image, which is not selected by that
    other.editor.view.dragging = null; // Firefox tells nobody about the end of a drag whose image is gone
    setTimeout(() => {
      if (this.editor.state.doc === doc || other.editor.isDestroyed) return; // it was not taken here
      const { tr } = other.editor.state;
      if (node) node.replace(tr);
      else tr.deleteSelection();
      other.editor.view.dispatch(tr);
    });
  }

  lookUp: RichTextContext["lookUp"] = async (address) => arriving.get(address) ?? this.ctx.lookUp(address);

  // take puts the images among the files into the text, in place of what is selected or where they were dropped.
  private take(at?: number): boolean {
    const { ctx, editor, files } = this;
    if (files.length === 0) return false;
    const images = ctx.allows("image") ? files.filter((file) => file.type.startsWith("image/")) : [];
    if (images.length < files.length) ctx.extras.toast("err", ctx.allows("image") ? "Only images can be put here. Use the link button for other files." : "Files cannot be put here.");
    const { from, to } = editor.state.selection;
    if (images.length > 0)
      editor.chain().focus().insertContentAt(at ?? { from, to }, images.map((file) => ({ type: "image", attrs: { src: this.upload(file) } }))).run();
    return true; // or the browser opens the file in place of the admin
  }

  // link makes a link of the selected words or image when an address is pasted over them, unless they are an address themselves.
  private link(pasted: string): boolean {
    const { state, schema } = this.editor;
    const { from, to } = state.selection;
    const words = state.doc.textBetween(from, to, " ", (node) => (node.type.name === "image" ? "image" : ""));
    const [address] = addressesIn(pasted);
    if (!schema.marks.link || !words.trim() || isAddress(words) || address?.value !== pasted) return false;
    return this.editor.commands.setLink({ href: address.href });
  }

  // upload returns the address that an image has until it is on the server.
  private upload(file: File): string {
    const address = `${ARRIVING}${++uploads}`;
    const url = URL.createObjectURL(file);
    arriving.set(address, { title: file.name, url });
    void this.ctx.uploadImage(file, () => [...texts].some((text) => text.count((src) => src === address) > 0)).then((image) => {
      arriving.delete(address);
      arrived.set(address, image?.src ?? "");
      for (const text of texts) {
        text.settle();
        text.tell();
      }
      URL.revokeObjectURL(url);
    });
    return address;
  }

  private count(isOne: (src: string) => boolean): number {
    let found = 0;
    this.editor.state.doc.descendants((node) => void (isOne(node.attrs.src) && found++));
    return found;
  }

  // waitsFor is how many images in it are on their way.
  get waitsFor(): number { return arriving.size === 0 ? 0 : this.count((src) => arriving.has(src)); }

  // settle gives an image that has arrived its address, and takes it out if the server has refused it. For Undo it was like that from
  // the beginning, but it can bring an image back that has arrived in between, and so can Ctrl+V.
  private settle() {
    if (arrived.size === 0 || !this.editor || this.editor.isDestroyed) return;
    const { tr, doc } = this.editor.state;
    doc.descendants((node, pos) => {
      const src = arrived.get(node.attrs.src);
      if (src === undefined) return;
      const at = tr.mapping.map(pos);
      if (src) tr.setNodeAttribute(at, "src", src);
      else tr.delete(at, at + node.nodeSize);
    });
    if (tr.docChanged) this.editor.view.dispatch(tr.setMeta("addToHistory", false));
  }

  // setValue is show for what comes from outside. An image on its way is not in the value yet.
  setValue(value: string) {
    if (value !== this.value || this.waitsFor > 0) this.show(value);
  }

  // show replaces the text without telling the form. Undo can take it back.
  show(value: string) {
    this.value = value;
    if (this.source !== null) this.source = value;
    const { from, to } = this.editor.state.selection;
    this.fill(value).setTextSelection({ from, to }).run();
    this.written = write(this.editor.state.doc);
    this.tell();
  }

  editSource(value: string) {
    this.source = value;
    this.send(value);
    this.tell();
  }

  // toggleSource opens the HTML or closes it. Who has clicked wants to write there. With the keyboard one stays on the button.
  toggleSource(isClick: boolean) {
    const { source } = this;
    this.wantsKeyboard = isClick;
    this.source = source === null ? this.value : null;
    if (source !== null && source !== this.written) {
      this.show(source);
      if (this.written !== source) this.send(this.written); // what is shown is what is stored
    }
    this.tell();
  }

  selection(): string {
    const { area } = this;
    if (area) return area.value.slice(area.selectionStart, area.selectionEnd);
    const { doc, selection } = this.editor.state;
    return doc.textBetween(selection.from, selection.to, "\n");
  }

  insert(html: string) {
    const { area, ctx, editor } = this;
    if (!area) return void editor.chain().focus().insertContent(piece(html, editor.schema, ctx.allows)).run();
    area.setRangeText(html, area.selectionStart, area.selectionEnd, "end");
    this.editSource(area.value);
  }
}

// filesOf has nothing for a text: Excel adds an image of its table. An image of another text of this admin has its address.
function filesOf(data: DataTransfer | null): File[] {
  const { body } = new DOMParser().parseFromString(data?.getData("text/html") ?? "", "text/html");
  if (body.textContent!.trim() || body.querySelector("img[src^='image:']")) return [];
  // A screenshot is always called image.png.
  return [...(data?.files ?? [])].map((file) => (/^image\.\w+$/.test(file.name) ? new File([file], `Pasted ${file.name}`, { type: file.type }) : file));
}
