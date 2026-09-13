// Rich text editor: contenteditable region with a small formatting toolbar
// and a source-view toggle. Toolbar buttons are HeroUI v3 Buttons.

import { useEffect, useRef, useState } from "react";
import { Button } from "@heroui/react";

function ToolBtn({ label, title, onClick }: { label: string; title: string; onClick: () => void }) {
  return (
    <Button
      type="button"
      size="sm"
      variant="tertiary"
      aria-label={title}
      className="px-2 py-0.5 text-xs font-semibold"
      // Keep the selection in the editor: stop focus moving to the button.
      onMouseDown={(e) => e.preventDefault()}
      onPress={onClick}
    >
      {label}
    </Button>
  );
}

export function RichTextEditor({ html, onChange }: { html: string; onChange: (html: string) => void }) {
  const ref = useRef<HTMLDivElement>(null);
  const [sourceMode, setSourceMode] = useState(false);
  const [source, setSource] = useState(html);

  // Seed the contenteditable once on mount; afterwards only user input or
  // toolbar commands change it (avoids clobbering while typing).
  useEffect(() => {
    if (ref.current && ref.current.innerHTML !== html) {
      ref.current.innerHTML = html;
    }
  }, []);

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
    <div className="mt-1 overflow-hidden rounded-lg border border-slate-300 bg-white">
      <div className="flex flex-wrap items-center gap-1.5 border-b border-slate-200 bg-slate-50 px-2 py-1.5">
        <ToolBtn label="B" title="Bold" onClick={() => exec("bold")} />
        <ToolBtn label="I" title="Italic" onClick={() => exec("italic")} />
        <ToolBtn label="H2" title="Heading" onClick={() => exec("formatBlock", "h2")} />
        <ToolBtn label="• List" title="Bulleted list" onClick={() => exec("insertUnorderedList")} />
        <ToolBtn
          label="Link"
          title="Insert link"
          onClick={() => {
            const url = window.prompt("Link URL");
            if (url) exec("createLink", url);
          }}
        />
        <span className="flex-1" />
        <ToolBtn label={sourceMode ? "WYSIWYG" : "Source"} title="Toggle source view" onClick={toggleSource} />
      </div>
      {/* The editor stays mounted in both modes so its content survives the
          toggle; only the visible representation changes. */}
      <div
        ref={ref}
        contentEditable
        suppressContentEditableWarning
        className={`p-3 text-sm text-slate-800 outline-none ${sourceMode ? "hidden" : "min-h-36"}`}
        onInput={() => {
          if (ref.current) onChange(ref.current.innerHTML);
        }}
      />
      {sourceMode && (
        <textarea
          className="min-h-36 w-full resize-y bg-white p-3 font-mono text-xs text-slate-800 outline-none"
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
