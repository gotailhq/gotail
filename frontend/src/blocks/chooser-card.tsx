// The card that shows what a field refers to, and opens the chooser.

import type { ComponentProps } from "react";
import { Button } from "@heroui/react";
import { useCan } from "../auth";
import { ChooseModal } from "./chooser-modal";
import { IconAction } from "../buttons";
import { CloseIcon, WarningIcon } from "../icons";
import { useApiQuery } from "../query";
import { type Thumb, Thumbnail } from "../ui";

export function ChooserCard({
  icon,
  thumbnail,
  title,
  gone,
  subtitle,
  actionLabel,
  onOpen,
  onClear,
}: {
  icon: React.ReactNode;
  thumbnail?: Thumb;
  title: string;
  gone?: string; // what was deleted, such as "image"
  subtitle?: string;
  actionLabel: string;
  onOpen: () => void;
  onClear?: () => void;
}) {
  return (
    <div className="mt-1 flex items-center gap-3 rounded-lg border border-border bg-surface-secondary p-2.5">
      {thumbnail ? (
        <Thumbnail of={thumbnail} className="size-10 shrink-0 rounded-md" />
      ) : (
        <span className={`grid size-10 shrink-0 place-items-center rounded-md bg-surface ${gone ? "text-danger-soft-foreground" : "text-muted"}`}>{gone ? <WarningIcon className="size-5" /> : icon}</span>
      )}
      <div className="min-w-0 flex-1">
        <p className="truncate text-sm font-medium">{gone ? `This ${gone} was deleted` : title}</p>
        {subtitle && <p className="truncate text-xs text-muted">{subtitle}</p>}
      </div>
      <Button size="sm" variant="secondary" onPress={onOpen}>
        {actionLabel}
      </Button>
      {onClear && <IconAction label="Clear selection" icon={<CloseIcon className="size-4" />} onPress={onClear} />}
    </div>
  );
}

export function useSelected<T, R>(path: string, perm: string, pick: (data: T) => R | null): { sel: R | null; isGone: boolean } {
  const enabled = useCan()(perm) && path !== "";
  const { data } = useApiQuery<T>(path, { enabled, staleTime: 5 * 60_000 });
  const sel = enabled && data ? pick(data) : null;
  return { sel, isGone: enabled && !!data && !sel };
}

export type Choices = Pick<ComponentProps<typeof ChooseModal>, "noun" | "list" | "inlineCreate" | "emptyHint">;
