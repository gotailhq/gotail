import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Select } from "@heroui/react";
import { ApiError, api } from "../api";
import { PERM, useAuth, useCan } from "../auth";
import { ConfirmDialog, DeleteAction } from "../confirm";
import { SelectList } from "../form-layout";
import { andList, count, daysLeft, formatDateTime, quoted } from "../format";
import { ForbiddenPage } from "../guard";
import { reasonOf, useDocumentTitle } from "../hooks";
import { TrashIcon } from "../icons";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { toast } from "../toast";
import { newsOf, PAGE_LISTS, questionOf, restore, TRASH_PERMS } from "../trash";
import { EmptyState, FailureBanner, MutedText, PageHeader, When } from "../ui";
import { NotFoundPage } from "./not-found";
import { MoveDialog } from "./pages-list";

// One deleted thing (Go: trashRow in internal/admin/api_trash.go).
type TrashRow = {
  id: number;
  kind: string; // "page", "image", "document" or "snippet:authors"
  kind_label: string;
  type?: string; // of a page
  type_label?: string;
  title: string;
  below?: number; // how many pages went with a page
  deleted_by?: string;
  deleted_at: string;
  until?: string;
  may_delete: boolean; // for good
};

type TrashData = {
  rows: TrashRow[];
  total: number;
  kinds: { value: string; label: string }[];
  all: number; // whatever the search
  may_delete: number; // how many of them one can delete for good, up to the newest
  newest: number;
};

const EVERY = "every";

export function TrashPage() {
  const can = useCan();
  const { trashDays } = useAuth();
  if (trashDays === 0) return <NotFoundPage />; // it is switched off
  if (!TRASH_PERMS.some((perm) => can(perm))) return <ForbiddenPage perm={PERM.pageDelete} />;
  return <Trash trashDays={trashDays} />;
}

// The time that something stays is in the list, where one needs it, and in no text.
function Trash({ trashDays }: { trashDays: number }) {
  useDocumentTitle("Trash bin");
  const crumbs = useCan()(PERM.settingsView) ? [{ label: "Settings", url: "/settings" }, { label: "Trash bin" }] : undefined;
  const nav = useNavigate();
  const [params, setParams] = useSearchParams();
  const kind = params.get("kind") ?? EVERY;
  const list = useSearchList<TrashData>("/trash", "the trash bin", { filters: kind === EVERY ? {} : { kind }, staleTime: 0 });
  const { data, failure, q } = list;
  const [busy, setBusy] = useState(0);
  const [homeless, setHomeless] = useState<{ row: TrashRow; why: string } | null>(null);
  const [emptying, setEmptying] = useState(false);

  const nameOf = (row: TrashRow) => row.title || "(untitled)";
  const everyList = () => invalidateApi("/trash", ...PAGE_LISTS, "/media", "/documents", "/snippets");
  const afterDeleting = () => invalidateApi("/trash", "/redirects"); // those to a page go with it

  // bringBack answers whether it worked. A page without its place gets the dialog that asks for a new one.
  async function bringBack(row: TrashRow, parent?: number): Promise<boolean> {
    setBusy(row.id);
    try {
      const back = await restore(row.id, parent);
      toast("ok", `${row.kind.startsWith("snippet:") ? "Entry" : row.kind_label} restored`, { description: newsOf(back), action: { label: "Open", run: () => nav(back.url) } });
      return true;
    } catch (err) {
      if (parent === undefined && err instanceof ApiError && err.fields.includes("parent")) setHomeless({ row, why: err.message });
      else toast("err", reasonOf(err, "It could not be restored"));
      return false;
    } finally {
      await everyList();
      setBusy(0);
    }
  }

  async function deleteForGood(row: TrashRow) {
    await api.del(`/trash/${row.id}`);
    toast("ok", "Deleted for good");
    await afterDeleting();
  }

  async function empty() {
    try {
      const { deleted } = await api.post<{ deleted: number }>("/trash/empty", { newest: data?.newest });
      toast("ok", `${count(deleted, "item")} deleted for good`);
    } finally {
      await afterDeleting(); // when one thing has to stay, the others are gone all the same
    }
  }

  function showKind(next: string) {
    setParams(
      (now) => {
        now.delete("page");
        if (next === EVERY) now.delete("kind");
        else now.set("kind", next);
        return now;
      },
      { replace: true, preventScrollReset: true }
    );
  }

  const isNarrowed = !!q || kind !== EVERY;
  const { all, may_delete: mine } = data ?? { all: 0, may_delete: 0 };
  return (
    <div>
      <PageHeader title="Trash bin" description="Here you can restore what was deleted." crumbs={crumbs}>
        {mine > 0 && (
          <Button size="sm" variant="danger-soft" onPress={() => setEmptying(true)}>
            <TrashIcon className="size-4" />
            Empty trash bin
          </Button>
        )}
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      {data && all === 0 ? (
        <EmptyState
          icon={<TrashIcon className="size-5" />}
          title="The trash bin is empty"
          // Not everything goes here: a snippet does when its type has a DeletedAt.
          description={`Deleted ${andList(data.kinds.map((k) => k.label.toLowerCase()), 5)} will show up here.`}
        />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search by title" noun="item">
            <Select aria-label="Kind" className="w-52" value={kind} onChange={(v) => showKind(String(v ?? EVERY))}>
              <SelectList options={[{ value: EVERY, label: "Every kind" }, ...(data?.kinds ?? [])]} />
            </Select>
          </ListSearch>
          <ListTable
            label="Trash bin"
            rows={data?.rows}
            error={list.error}
            id={(row) => row.id}
            nothing={q ? `Nothing in the trash bin matches “${q}”.` : isNarrowed ? "Nothing of this kind is in the trash bin." : undefined}
            columns={[
              {
                title: "Title",
                cell: (row) => (
                  <>
                    <span className="font-medium [overflow-wrap:anywhere]">{nameOf(row)}</span>
                    {!!row.below && <MutedText className="block text-xs">with {count(row.below, "page")} below it</MutedText>}
                  </>
                ),
              },
              {
                title: "Kind",
                className: "text-muted",
                cell: (row) => row.type_label ?? row.kind_label,
              },
              { title: "Deleted", className: "whitespace-nowrap text-muted", cell: (row) => <When at={row.deleted_at} /> },
              { title: "By", className: "whitespace-nowrap text-muted", cell: (row) => row.deleted_by },
              ...(trashDays > 0
                ? [{ title: "Time\u00a0left", className: "whitespace-nowrap text-muted", cell: (row: TrashRow) => <span title={`Gone for good on ${formatDateTime(row.until ?? "")}`}>{daysLeft(row.until ?? "")}</span> }]
                : []),
            ]}
            hasWideActions
            actions={(row) => (
              <>
                {/* Not for the second click of a double click: by then the next row may have come below the mouse. */}
                <span className="contents" onClickCapture={(e) => e.detail > 1 && e.stopPropagation()}>
                  <Button size="sm" variant="ghost" aria-label={`Restore ${nameOf(row)}`} isPending={busy === row.id} isDisabled={busy !== 0} onPress={() => void bringBack(row)}>
                    Restore
                  </Button>
                </span>
                {row.may_delete ? (
                  <DeleteAction
                    of={nameOf(row)}
                    label="Delete for good"
                    title={questionOf(nameOf(row), " for good")}
                    body={`${row.kind === "page" ? `Its history${row.below ? ` and the ${row.below === 1 ? "page" : count(row.below, "page")} below it` : ""} will be deleted too. ` : ""}You can't undo this.`}
                    action={() => deleteForGood(row)}
                  />
                ) : (
                  <span className="w-8" />
                )}
              </>
            )}
          />
          <ListPager list={list} />
        </>
      )}

      <ConfirmDialog
        title="Empty the trash bin?"
        body={
          <>
            {mine < all ? `${mine} of the ${all} items` : all === 1 ? "The one item in it" : all === 2 ? "Both items" : `All ${all} items`} will be deleted for good
            {isNarrowed && ", also those that you don't see right now"}.{" "}
            {mine < all && `The ${all - mine === 1 ? "other one was" : "others were"} published, and your group may not take pages offline. `}You can't undo this.
          </>
        }
        confirmLabel="Empty trash bin"
        isOpen={emptying}
        onOpenChange={setEmptying}
        action={empty}
      />
      {homeless && (
        <MoveDialog
          pages={[{ id: 0, type: homeless.row.type ?? "", type_label: homeless.row.type_label ?? "" }]}
          heading={`Where should ${quoted(nameOf(homeless.row))} go?`}
          intro={homeless.why}
          actionLabel="Restore here"
          busy={busy !== 0}
          onClose={() => setHomeless(null)}
          onMove={(parent) => bringBack(homeless.row, parent)}
        />
      )}
    </div>
  );
}
