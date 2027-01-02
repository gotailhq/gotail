// The card that shows what a field refers to, and opens the chooser.

import { type ComponentProps, type ReactNode, useId } from "react";
import { Button, buttonVariants } from "@heroui/react";
import { Link } from "react-router-dom";
import { ApiError } from "../api";
import { useCan } from "../auth";
import { ChooseModal } from "./chooser-modal";
import { IconAction, NEW_TAB } from "../buttons";
import { CloseIcon, ExternalLinkIcon, SwapIcon, WarningIcon } from "../icons";
import { useApiQuery } from "../query";
import { type Thumb, Thumbnail } from "../ui";

export function ChooserCard({
  noun,
  choose = `Choose ${noun}`,
  icon,
  thumbnail,
  title,
  subtitle,
  isChosen,
  isGone,
  mayChoose,
  view,
  onOpen,
  onClear,
}: {
  noun: string; // "image", "page", or "entry" of a snippet
  choose?: string;
  icon: React.ReactNode;
  thumbnail?: Thumb;
  title: string;
  subtitle?: string;
  isChosen: boolean;
  isGone: boolean; // what was chosen is deleted
  mayChoose: boolean;
  view: string; // where the admin shows what is chosen, or "" if it is gone or this account may not see it
  onOpen: () => void;
  onClear?: () => void;
}) {
  const chosen = useId(); // or a screen reader says "Change image", and not which one there is
  return (
    <div className="chooser-card @container mt-1 rounded-lg border border-border bg-surface-secondary p-2.5">
      <div className="flex items-center gap-3 @max-[400px]:gap-2">
        {thumbnail ? (
          <Thumbnail of={thumbnail} className="size-10 shrink-0 rounded-md" />
        ) : (
          <span className={`grid size-10 shrink-0 place-items-center rounded-md bg-surface ${isGone ? "text-danger-soft-foreground" : "text-muted"}`}>{isGone ? <WarningIcon className="size-5" /> : icon}</span>
        )}
        <div className="min-w-0 flex-1">
          {/* "No image chosen" is in one piece or, where it does not fit, in a second line that nobody sees: the button beside it says enough. */}
          <p id={chosen} className={`text-sm font-medium ${isChosen || isGone ? "truncate" : "flex h-5 flex-wrap overflow-hidden whitespace-nowrap before:h-5 before:content-['']"}`} title={isGone ? undefined : title}>
            {isGone ? `This ${noun} was deleted` : title}
          </p>
          {subtitle && <p className="truncate text-xs text-muted">{subtitle}</p>}
        </div>
        <div className="flex shrink-0 items-center gap-2 @max-[400px]:gap-0.5">
          {view && (
            <Link to={view} {...NEW_TAB} title="View" aria-label={`View ${noun} in a new tab`} aria-describedby={chosen} className={`${buttonVariants({ size: "sm", variant: "secondary" })} ${ONLY_ICON}`}>
              <Part icon={<ExternalLinkIcon className="size-4" />}>View</Part>
            </Link>
          )}
          {isChosen ? (
            <span className="inline-flex" title="Change">
              <Button size="sm" variant="secondary" className={ONLY_ICON} aria-label={`Change ${noun}`} aria-describedby={chosen} isDisabled={!mayChoose} onPress={onOpen}>
                <Part icon={<SwapIcon className="size-4" />}>Change</Part>
              </Button>
            </span>
          ) : (
            <Button size="sm" variant="secondary" aria-describedby={chosen} isDisabled={!mayChoose} onPress={onOpen}>
              {choose}
            </Button>
          )}
          {onClear && <IconAction label="Clear selection" icon={<CloseIcon className="size-4" />} onPress={onClear} />}
        </div>
      </div>
      {!mayChoose && <MayNotSee noun={noun} />}
    </div>
  );
}

export const MayNotSee = ({ noun }: { noun: string }) => <p className="mt-2 text-xs text-muted">Your group may not see {noun === "entry" ? "entries" : `${noun}s`}.</p>;

// On a narrow card there is only room for the icons.
const ONLY_ICON = "@max-[400px]:size-8 @max-[400px]:min-w-8 @max-[400px]:p-0";

const Part = ({ icon, children }: { icon: ReactNode; children: string }) => (
  <>
    {icon}
    <span className="@max-[400px]:hidden">{children}</span>
  </>
);

export function useSelected<T, R>(path: string, perm: string, pick: (data: T) => R | null): { sel: R | null; isGone: boolean; mayChoose: boolean } {
  const mayChoose = useCan()(perm);
  const enabled = mayChoose && path !== "";
  const { data, error } = useApiQuery<T>(path, { enabled, staleTime: 5 * 60_000 });
  // Of what is gone there are no rows, and for a type of snippets that the project does not have any more there is a 404.
  const isMissing = error instanceof ApiError && error.status === 404;
  const sel = enabled && data && !isMissing ? pick(data) : null;
  return { sel, isGone: enabled && (isMissing || !!data) && !sel, mayChoose };
}

export type Choices = Pick<ComponentProps<typeof ChooseModal>, "noun" | "nouns" | "of" | "list" | "create" | "inlineCreate" | "emptyHint" | "takes">;
