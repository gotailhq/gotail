// The admin's messages, shown by the <Toast.Provider> of app.tsx.

import { toast as hero } from "@heroui/react";

export const toast = (kind: "ok" | "err", text: string) => void (kind === "ok" ? hero.success(text) : hero.danger(text));
