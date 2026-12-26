// The card that shows what a field refers to, and opens the chooser.

import { type ComponentProps, useId } from "react";
import { Button } from "@heroui/react";
import { useCan } from "../auth";
import { ChooseModal } from "./chooser-modal";
import { IconAction } from "../buttons";
import { CloseIcon, WarningIcon } from "../icons";
import { useApiQuery } from "../query";
import { type Thumb, Thumbnail } from "../ui";

export function ChooserCard({
  noun,
  icon,
  thumbnail,
  title,
  subtitle,
  isChosen,
  isGone,
  onOpen,
  onClear,
}: {
  noun: string; // "image", "page"
  icon: React.ReactNode;
  thumbnail?: Thumb;
  title: string;
  subtitle?: string;
  isChosen: boolean;
  isGone: boolean; // what was chosen is deleted
  onOpen: () => void;
  onClear?: () => void;
}) {
  const chosen = useId(); // or a screen reader says "Change image", and not which one there is
  return (
    <div className="@container mt-1 rounded-lg border border-border bg-surface-secondary p-2.5">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        {thumbnail ? (
          <Thumbnail of={thumbnail} className="size-10 shrink-0 rounded-md" />
        ) : (
          <span className={`grid size-10 shrink-0 place-items-center rounded-md bg-surface ${isGone ? "text-danger-soft-foreground" : "text-muted"}`}>{isGone ? <WarningIcon className="size-5" /> : icon}</span>
        )}
        <div className="min-w-0 flex-1">
          <p id={chosen} className="line-clamp-2 text-sm font-medium wrap-anywhere">{isGone ? `This ${noun} was deleted` : title}</p>
          {subtitle && <p className="truncate text-xs text-muted">{subtitle}</p>}
        </div>
        {/* On a narrow card a row of their own, below the title, or there is no room left for it. */}
        <div className="flex items-center gap-3 @max-[400px]:w-full @max-[400px]:ps-13">
          <Button size="sm" variant="secondary" aria-describedby={chosen} onPress={onOpen}>
            {isChosen ? "Change" : "Choose"} {noun}
          </Button>
          {onClear && <IconAction label="Clear selection" icon={<CloseIcon className="size-4" />} onPress={onClear} />}
        </div>
      </div>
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
