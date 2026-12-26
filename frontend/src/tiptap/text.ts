// Text is one rich text on the screen: Tiptap's editor, or the HTML of the source view.

import { Editor } from "@tiptap/core";
import type { RichTextContext } from "../extensions";
import { afterPaint } from "../hooks";
import { clean, extensionsFor, piece, read, write } from "./html";

export class Text {
  readonly element = document.createElement("div");
  readonly editor: Editor;
  // The text of the source view, or null while it is closed.
  source: string | null = null;
  area: HTMLTextAreaElement | null = null;
  private value: string;
  // What the editor makes of value. It differs from HTML that somebody has written.
  private written: string;
  private listeners = new Set<() => void>();
  private isWaiting = false;

  constructor(readonly ctx: RichTextContext) {
    this.value = ctx.value;
    this.editor = new Editor({
      element: this.element,
      extensions: extensionsFor(ctx.lookUp, ctx.allows),
      content: read(ctx.value, ctx.allows),
      editable: !ctx.readOnly,
      editorProps: {
        attributes: { class: "rich-text", role: "textbox", "aria-multiline": "true", "aria-label": ctx.label, "aria-readonly": String(ctx.readOnly) },
        transformPastedHTML: (html) => {
          if (/<img\b[^>]*\bsrc=["']?(file:|data:image\/(png|jpe?g))/i.test(html)) ctx.extras.toast("err", "Images cannot be pasted from another program. Use the image button.");
          return clean(html, ctx.allows);
        },
        handleDrop: (_, event) => this.refuseFiles(event.dataTransfer),
        handlePaste: (_, event) => !event.clipboardData?.getData("text/html") && this.refuseFiles(event.clipboardData),
      },
      onTransaction: () => this.tellSoon(),
      onUpdate: () => {
        const next = write(this.editor.state.doc);
        if (next === this.written) return;
        this.written = next;
        this.send(next);
      },
    });
    this.written = write(this.editor.state.doc);
  }

  subscribe = (listener: () => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  private send(value: string) {
    this.value = value;
    this.ctx.onChange(value);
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

  private refuseFiles(data: DataTransfer | null): boolean {
    if (!data?.files.length) return false;
    this.ctx.extras.toast("err", "Files cannot be put here. Use the image or the link button.");
    return true; // or the browser opens the file in place of the admin
  }

  // show replaces the text without telling the form. Undo can take it back.
  show(value: string) {
    this.value = value;
    if (this.source !== null) this.source = value;
    const { from, to } = this.editor.state.selection;
    this.editor.chain().setContent(read(value, this.ctx.allows), { emitUpdate: false }).setTextSelection({ from, to }).run();
    this.written = write(this.editor.state.doc);
    this.tell();
  }

  editSource(value: string) {
    this.source = value;
    this.send(value);
    this.tell();
  }

  toggleSource() {
    const { source } = this;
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
