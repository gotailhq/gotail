// Rich text editor: contenteditable region with a small formatting toolbar
// and a source-view toggle. Toolbar buttons are HeroUI v3 Buttons.

import { useEffect, useRef, useState } from "react";
import { Button } from "@heroui/react";
import { CloseIcon, ExternalLinkIcon } from "../icons";

function ToolBtn({
  children,
  title,
  onClick,
  active = false,
}: {
  children: React.ReactNode;
  title: string;
  onClick: () => void;
  active?: boolean;
}) {
  return (
    <Button
      type="button"
      size="sm"
      variant={active ? "secondary" : "tertiary"}
      aria-label={title}
      aria-pressed={active}
      className="px-2 py-0.5 text-xs font-semibold"
      // Keep the selection in the editor: stop focus moving to the button.
      onMouseDown={(e) => e.preventDefault()}
      onPress={onClick}
    >
      {children}
    </Button>
  );
}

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
        <ToolBtn title="Bold" onClick={() => exec("bold")}>
          <span className="font-bold">B</span>
        </ToolBtn>
        <ToolBtn title="Italic" onClick={() => exec("italic")}>
          <span className="italic">I</span>
        </ToolBtn>
        <ToolBtn title="Heading" onClick={() => exec("formatBlock", "h2")}>
          H2
        </ToolBtn>
        <ToolBtn title="Bulleted list" onClick={() => exec("insertUnorderedList")}>
          • List
        </ToolBtn>
        <ToolBtn
          title="Insert link"
          onClick={() => {
            const url = window.prompt("Link URL");
            if (url) exec("createLink", url);
          }}
        >
          <span className="inline-flex items-center gap-1">
            <ExternalLinkIcon className="size-3.5" />
            Link
          </span>
        </ToolBtn>
        <ToolBtn title="Clear formatting" onClick={() => exec("removeFormat")}>
          <CloseIcon className="size-3.5" />
        </ToolBtn>
        <span className="flex-1" />
        <ToolBtn title="Toggle source view" active={sourceMode} onClick={toggleSource}>
          {sourceMode ? "WYSIWYG" : "Source"}
        </ToolBtn>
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
