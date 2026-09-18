// Rich text editor: contenteditable region with a small formatting toolbar
// and a source-view toggle. Toolbar buttons are the same round icon-only
// buttons as the pages list's Actions column (ui.IconAction), so the whole
// admin speaks one visual language.

import { useEffect, useRef, useState } from "react";
import type { MouseEvent } from "react";
import { BoldIcon, CodeIcon, EraserIcon, HeadingIcon, ItalicIcon, LinkIcon, ListIcon } from "../icons";
import { IconAction } from "../ui";

// Keep the selection in the editor: stop focus moving to the button, so
// execCommand still acts on the text that was selected.
const keepSelection = (e: MouseEvent<HTMLButtonElement>) => e.preventDefault();

export function RichTextEditor({ html, onChange }: { html: string; onChange: (html: string) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [sourceMode, setSourceMode] = useState(false);
  const [source, setSource] = useState(html);

  // Keep the contenteditable in sync with the incoming value. Field values can
  // arrive after mount (the form state initializes from the API description a
  // render late), and without this the editor would show an empty box for
  // content that exists. Typing is never clobbered: input events push the same
  // HTML back up, so the effect sees no difference.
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

  return (
    <div className="mt-1 overflow-hidden rounded-lg border border-border bg-field">
      <div className="flex flex-wrap items-center gap-1.5 border-b border-separator bg-surface-secondary px-2 py-1.5">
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
        <IconAction label="Clear formatting" icon={<EraserIcon className="size-4" />} onPress={() => exec("removeFormat")} onMouseDown={keepSelection} />
        <span className="flex-1" />
        <IconAction
          label={sourceMode ? "Back to text view" : "View source"}
          icon={<CodeIcon className="size-4" />}
          active={sourceMode}
          onPress={toggleSource}
          onMouseDown={keepSelection}
        />
      </div>
      {/* The editor stays mounted in both modes so its content survives the
          toggle; only the visible representation changes. */}
      <div
        ref={ref}
        contentEditable
        suppressContentEditableWarning
        data-placeholder="Write the content…"
        className={`editor-surface p-3 text-sm outline-none ${sourceMode ? "hidden" : "min-h-36"}`}
        onInput={() => {
          if (ref.current) onChange(ref.current.innerHTML);
        }}
      />
      {sourceMode && (
        <textarea
          className="min-h-36 w-full resize-y bg-field p-3 font-mono text-xs text-foreground outline-none"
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
