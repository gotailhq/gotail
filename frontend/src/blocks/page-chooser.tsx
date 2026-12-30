// Choosing a page.

import { useState } from "react";
import { Link } from "react-router-dom";
import { PERM } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { type PageChoice, pageChoices, pageItemPath, type PageLimits, pagesBrowsePath, pagesPath } from "./chooserdata";
import { PagesIcon } from "../icons";
import type { PageRow } from "../types";

export function PageChooser({
  value,
  onChange,
  excludeId = 0,
  types,
  liveOnly = false,
  asParent = false,
}: {
  value: number;
  onChange: (id: number) => void;
  // The page being edited, which must not point at itself.
  excludeId?: number;
  // Content types that can be chosen. Empty means any.
  types?: string[];
  liveOnly?: boolean;
  // The choice says where a page goes. 0 is the top level.
  asParent?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const { sel, isGone, mayChoose } = useSelected(value ? pageItemPath(value) : "", PERM.pageView, (d: { rows: PageRow[] }): PageChoice | null => d.rows[0] ?? null);
  const topLevel = asParent ? { value: 0, label: "Top level", hint: "Not inside any other page" } : undefined;
  const atTopLevel = !!topLevel && value === topLevel.value;

  return (
    <div>
      <ChooserCard
        noun="page"
        icon={<PagesIcon className="size-5" />}
        title={atTopLevel ? topLevel.label : sel ? sel.title : value ? `Page #${value}` : "No page chosen"}
        isChosen={atTopLevel || !!value}
        isGone={isGone}
        mayChoose={mayChoose}
        view={sel ? `/pages/${value}` : ""}
        subtitle={atTopLevel ? topLevel.hint : sel?.url}
        onOpen={() => setOpen(true)}
        onClear={value && !asParent ? () => onChange(0) : undefined}
      />
      <ChooseModal open={open} onOpenChange={setOpen} topLevel={topLevel} initialId={value} onPick={onChange} {...pagesToChoose({ excludeId, types, liveOnly, parentOf: topLevel && "page" })} />
    </div>
  );
}

export const pagesToChoose = (limits: PageLimits): Choices => ({
  noun: "page",
  list: {
    path: (q, page) => pagesPath(q, page, limits),
    items: (d: any) => pageChoices(d, { excludeId: limits.excludeId, parentOf: limits.parentOf }),
    browse: { path: pagesBrowsePath, items: (d: any) => pageChoices(d, limits) },
  },
  emptyHint: (
    <span className="mt-1 block">
      {limits.types?.length ? "There are no pages yet that can be chosen here. " : ""}
      <Link to="/pages" className="text-accent-soft-foreground hover:underline">
        Add a page from the Pages section.
      </Link>
    </span>
  ),
});
