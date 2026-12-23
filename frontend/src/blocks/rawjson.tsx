// Raw-JSON fallback editor for block kinds without a dedicated editor.

import { useState } from "react";
import { TextArea } from "@heroui/react";

export function RawJsonEditor({ value, onChange }: { value: any; onChange: (v: any) => void }) {
  const [text, setText] = useState(() => JSON.stringify(value ?? {}, null, 2));
  const [bad, setBad] = useState(false);
  return (
    <div className="mt-1">
      <TextArea
        aria-label="Raw JSON value"
        className="min-h-24 w-full font-mono text-xs"
        value={text}
        onChange={(e) => {
          setText(e.target.value);
          try {
            onChange(JSON.parse(e.target.value));
            setBad(false);
          } catch {
            setBad(true);
          }
        }}
      />
      {bad && <p className="mt-1 text-xs text-danger-soft-foreground">Not valid JSON — the last valid value is kept.</p>}
    </div>
  );
}
