// The admin's messages, shown by the <Toast.Provider> of app.tsx.

import { toast as hero } from "@heroui/react";

type More = { description?: string; action?: { label: string; run: () => void } };

// toast shows a message, with a second line and a button if there are any.
export function toast(kind: "ok" | "err", text: string, { description, action }: More = {}) {
  const press = () => {
    hero.close(id);
    action?.run();
  };
  const id = hero[kind === "ok" ? "success" : "danger"](text, {
    description,
    timeout: description || action ? 10_000 : undefined, // there is more to read, or something to press
    actionProps: action && { children: action.label, variant: "outline", onPress: press },
  });
}
