// The admin's messages, shown by the <Toast.Provider> of app.tsx.

import { toast as hero } from "@heroui/react";

// action is a button in the message, which stays longer then.
export function toast(kind: "ok" | "err", text: string, { action }: { action?: { label: string; run: () => void } } = {}) {
  const show = kind === "ok" ? hero.success : hero.danger;
  const press = () => {
    hero.close(shown);
    action?.run();
  };
  const shown = show(text, action && { timeout: 10_000, actionProps: { children: action.label, variant: "outline", onPress: press } });
}
