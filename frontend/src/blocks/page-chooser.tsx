// Choosing a page.

import { createContext, useContext, useState } from "react";
import { Link } from "react-router-dom";
import { PERM } from "../auth";
import { type Choices, ChooserCard, useSelected } from "./chooser-card";
import { ChooseModal } from "./chooser-modal";
import { itemsPath, type PageChoice, pageChoices, type PageLimits, pagesBrowsePath, pagesPath } from "./chooserdata";
import { PagesIcon } from "../icons";
import type { PageRow } from "../types";

// EditedPage is the page that a form is about, and those above it from the top. It must not point at itself, and a chooser opens
// in its section.
export const EditedPage = createContext<{ id: number; above: { id: number; title: string }[] }>({ id: 0, above: [] });

export function PageChooser({
  value,
  onChange,
  types,
  liveOnly = false,
  asParent = false,
}: {
  value: number;
  onChange: (id: number) => void;
  // Content types that can be chosen. Empty means any.
  types?: string[];
  liveOnly?: boolean;
  // The choice says where a page goes. 0 is the top level.
  asParent?: boolean;
}) {
  const edited = useContext(EditedPage);
  const [open, setOpen] = useState(false);
  const { sel, isGone, mayChoose } = useSelected(value ? itemsPath("page", "", [value]) : "", PERM.pageView, (d: { rows: PageRow[] }): PageChoice | null => d.rows[0] ?? null);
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
      <ChooseModal open={open} onOpenChange={setOpen} topLevel={topLevel} initialId={value} start={edited.above} onPick={onChange} {...pagesToChoose({ excludeId: edited.id, types, liveOnly, parentOf: topLevel && "page" })} />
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
