// The admin's messages, shown by the <Toast.Provider> of app.tsx.

import { toast as hero } from "@heroui/react";

type More = { description?: string; action?: { label: string; run: () => void } };

// toast shows a message, with a second line and a button if there are any. The same words again take the place of those
// before, or every Ctrl+S would add a message. The function that is returned takes the message away.
export function toast(kind: "ok" | "err", text: string, { description, action }: More = {}) {
  const before = hero.getQueue().visibleToasts.find(({ content }) => content.title === text && !content.description && !content.actionProps);
  if (before) hero.close(before.key);
  const press = () => {
    hero.close(id);
    action?.run();
  };
  const id = hero[kind === "ok" ? "success" : "danger"](text, {
    description: description || undefined,
    timeout: description || action ? 10_000 : undefined, // there is more to read, or something to press
    actionProps: action && { children: action.label, variant: "outline", onPress: press },
  });
  return () => hero.close(id);
}
