// The admin's messages, shown by the <Toast.Provider> of app.tsx.

import { toast as hero } from "@heroui/react";

type More = { description?: string; action?: { label: string; run: () => void } };

// toast shows a message, with a second line and a button if there are any. The same words again take the place of those
// before, or every Ctrl+S would add a message. The function that is returned takes the message away.
export function toast(kind: "ok" | "err", text: string, { description, action }: More = {}) {
  const before = hero.getQueue().visibleToasts.find(({ content }) => content.title === text && !content.description && !content.actionProps);
  if (before) hero.close(before.key);
  let run = action?.run;
  const press = () => {
    hero.close(id);
    run?.();
    run = undefined; // while the message fades out, its button can still be pressed
  };
  const id = hero[kind === "ok" ? "success" : "danger"](text, {
    description: description || undefined,
    timeout: description || action ? 10_000 : undefined, // there is more to read, or something to press
    actionProps: action && { children: action.label, variant: "outline", onPress: press },
  });
  return () => hero.close(id);
}

const TYPING = "input:not([type=checkbox], [type=radio], [type=file]), textarea, [contenteditable=true]";

// Ctrl+Z presses the newest Undo, or one would have to be at the message before it is gone. In a text it is for the text.
window.addEventListener("keydown", (e) => {
  if (!(e.metaKey || e.ctrlKey) || e.shiftKey || e.altKey || e.key.toLowerCase() !== "z" || document.activeElement?.matches(TYPING)) return;
  const { content } = hero.getQueue().visibleToasts.find(({ content }) => content.actionProps?.children === "Undo") ?? {};
  if (!content) return;
  e.preventDefault();
  (content.actionProps!.onPress as () => void)();
});
