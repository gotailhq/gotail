// Raw-JSON fallback editor for block kinds without a dedicated editor.

import { useState } from "react";
import { inputClass } from "../fields";

export function RawJsonEditor({ value, onChange }: { value: any; onChange: (v: any) => void }) {
  const [text, setText] = useState(() => JSON.stringify(value ?? {}, null, 2));
  const [bad, setBad] = useState(false);
  return (
    <div className="mt-1">
      <textarea
        className={`${inputClass} min-h-24 font-mono text-xs`}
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
      {bad && <p className="mt-1 text-xs text-red-600">Not valid JSON — the last valid value is kept.</p>}
    </div>
  );
}
