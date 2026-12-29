// Raw-JSON fallback editor for block kinds without a dedicated editor.

import { useState } from "react";
import { TextArea } from "@heroui/react";
import { useOutside } from "../hooks";
import { inOrder, parseJSON } from "./streamfield";

type Props = { value: any; onChange: (v: any) => void };

export function RawJsonEditor({ value, onChange }: Props) {
  const [changes, sent] = useOutside(value);
  const send = (v: unknown) => {
    sent(v);
    onChange(v);
  };
  return <JsonText key={changes} value={value} onChange={send} />;
}

function JsonText({ value, onChange }: Props) {
  const [text, setText] = useState(() => JSON.stringify(value ?? {}, inOrder, 2));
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
            onChange(parseJSON(e.target.value));
            setBad(false);
          } catch {
            setBad(true);
          }
        }}
      />
      {bad && (
        <p role="alert" className="mt-1 text-xs text-danger-soft-foreground">
          Not valid JSON — the last valid value is kept.
        </p>
      )}
    </div>
  );
}
