// The admin's messages, shown by the <Toast.Provider> of main.tsx.

import { toast } from "@heroui/react";

type ToastFn = (kind: "ok" | "err", text: string) => void;

export function useToast(): ToastFn {
  return (kind, text) => {
    if (kind === "ok") toast.success(text);
    else toast.danger(text);
  };
}
