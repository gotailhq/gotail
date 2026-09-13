// Toast notifications backed by HeroUI v3's toast system (see the docs at
// heroui.com/docs/react/components/toast). The public API is unchanged for
// pages: useToast() returns (kind, text) => void.
//
// The <Toast.Provider> region is mounted in main.tsx; this module only maps
// the app's "ok"/"err" kinds onto HeroUI's semantic variants.

import { toast } from "@heroui/react";

type ToastFn = (kind: "ok" | "err", text: string) => void;

export function useToast(): ToastFn {
  return (kind, text) => {
    if (kind === "ok") toast.success(text);
    else toast.danger(text);
  };
}
