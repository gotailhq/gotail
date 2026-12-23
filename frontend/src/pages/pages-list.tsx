import { useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Button, Checkbox, Modal } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { api, ApiError } from "../api";
import { Allowed, PERM, useCan } from "../auth";
import { ChooseModal } from "../blocks/chooser-modal";
import { pageChoices, pagesBrowsePath, pagesPath } from "../blocks/chooserdata";
import { ActionControls, RowActions, useActionItems } from "../extension-actions";
import { actionContext, useActions, type ActionQuery, type ActionTarget } from "../extensions";
import { andList, count } from "../format";
import { useDocumentTitle, useFailure, useListSearch } from "../hooks";
import { ChevronRightIcon, ExternalLinkIcon, EyeIcon, MoveIcon, PagesIcon, PencilIcon, PlusIcon, TrashIcon, UploadIcon } from "../icons";
import { EditLink, ListPager, ListSearch, ListTable } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { useToast } from "../toast";
import type { Crumb, PageRow } from "../types";
import { ActionButton, ConfirmDialog, EmptyState, ExternalLink, FailureBanner, IconLink, LinkButton, MutedText, PageHeader, PageStatus } from "../ui";

type ListData = { rows: PageRow[]; total: number; takes_pages?: boolean; crumbs?: Crumb[] };

// One level of the page tree: the top level, or the pages below ?section=<id>.
export function PagesListPage() {
  const section = useSearchParams()[0].get("section") ?? "";
  // The key starts the search, the paging and the selection anew when another section opens.
  return <PagesLevel key={section} section={section} />;
}

function PagesLevel({ section }: { section: string }) {
  const search = useListSearch();
  const { q, page } = search;
  const { data, error, refetch } = useApiQuery<ListData>(q ? pagesPath(q, page) : pagesBrowsePath(Number(section), page), {
    placeholderData: keepPreviousData,
  });
  const failure = useFailure(error, "Failed to load pages");
  const mayEdit = useCan()(PERM.pageEdit);
  const list = { ...search, total: data?.total };

  // A search sends neither, so the last answer for the section is kept.
  const level = useRef<ListData>(undefined);
  if (data?.crumbs) level.current = data;
  const crumbs = level.current?.crumbs ?? [];
  const title = crumbs.length > 1 ? crumbs[crumbs.length - 1].label : "Pages";
  useDocumentTitle(title);

  const newPage = level.current?.takes_pages && (
    <Allowed perm={PERM.pageCreate}>
      <ActionButton to={section ? `/pages/new?parent=${section}` : "/pages/new"} icon={<PlusIcon className="size-4" />}>
        New page
      </ActionButton>
    </Allowed>
  );
  return (
    <div>
      <PageHeader title={title} description={section ? undefined : "The pages of the site, as a tree."} crumbs={crumbs.length > 1 ? crumbs : undefined}>
        {section && (
          <ActionButton to={`/pages/${section}`} variant="outline" icon={mayEdit ? <PencilIcon className="size-4" /> : <EyeIcon className="size-4" />}>
            {mayEdit ? "Edit this page" : "Open this page"}
          </ActionButton>
        )}
        {newPage}
      </PageHeader>
      <FailureBanner failure={failure} retry={refetch} />
      {data && data.total === 0 && !q && !search.query ? (
        <EmptyState
          icon={<PagesIcon className="size-5" />}
          title={section ? "No pages below this one yet" : "No pages yet"}
          description={section ? undefined : "Start with a home page. The other pages go below it."}
          action={newPage}
        />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search all pages by title" noun="page" />
          <PagesTable rows={data?.rows} error={error} nothing={q ? `No page matches “${q}”.` : undefined} />
          <ListPager list={list} />
        </>
      )}
    </div>
  );
}

type BulkResult = { id: number; title: string; ok: boolean; error?: string; message?: string };

// past completes "3 pages …", done completes "could not be …".
const VERB: Record<string, { past: string; done: string }> = {
  publish: { past: "published", done: "published" },
  unpublish: { past: "unpublished", done: "unpublished" },
  delete: { past: "deleted", done: "deleted" },
  move: { past: "moved", done: "moved" },
};

type PagesAction = {
  key: string;
  label: string;
  perm: string;
  // Why the action cannot be used on this selection, shown on hover. Empty when it can.
  why: string;
  icon: React.ReactNode;
  run: () => unknown;
};

const refused = (results: BulkResult[]) => results.filter((r) => !r.ok);

// slot: null keeps React Aria's table from overriding a checkbox's own state.
const checkboxProps = { slot: null } as const;

const Tick = () => (
  <Checkbox.Content>
    <Checkbox.Control>
      <Checkbox.Indicator />
    </Checkbox.Control>
  </Checkbox.Content>
);

function PagesTable({ rows: loaded, error, nothing }: { rows?: PageRow[]; error: Error | null; nothing?: string }) {
  const rows = loaded ?? [];
  const toast = useToast();
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState("");
  const [moving, setMoving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [inDialog, setInDialog] = useState<PageRow[]>([]);
  const [failures, setFailures] = useState<BulkResult[]>([]);

  const can = useCan();

  // report lists the pages an action refused, and keeps them selected for a second attempt.
  function report(results: BulkResult[]): BulkResult[] {
    const failed = refused(results);
    setFailures(failed);
    setSelected(new Set(failed.map((r) => r.id)));
    return failed;
  }

  // send runs one action on the pages and answers whether it worked for all of them.
  async function send(action: string, pages: PageRow[], extra?: Record<string, unknown>): Promise<boolean> {
    setBusy(action);
    try {
      const answer = await api.post<{ results: BulkResult[] }>("/pages/bulk", { action, ids: pages.map((p) => p.id), ...extra });
      const results = answer.results ?? [];
      const failed = report(results);
      const done = results.length - failed.length;
      await invalidateApi("/pages");
      if (done > 0) toast("ok", `${done} page${done === 1 ? "" : "s"} ${VERB[action].past}`);
      if (failed.length > 0) {
        toast("err", `${failed.length} page${failed.length === 1 ? "" : "s"} could not be ${VERB[action].done}`);
      }
      return failed.length === 0;
    } catch (e) {
      toast("err", e instanceof ApiError ? e.message : "The action failed");
      // The selection stays, so that the action can be tried again.
      return false;
    } finally {
      setBusy("");
    }
  }

  // Only what is on the screen: another page of the list has a selection of its own.
  const chosen = rows.filter((r) => selected.has(r.id));
  // One destination has to accept every page, so they must share a type.
  const movable = new Set(chosen.map((r) => r.type)).size === 1;
  const allSelected = rows.length > 0 && chosen.length === rows.length;
  const someSelected = chosen.length > 0 && !allSelected;

  const actions: PagesAction[] = [
    { key: "publish", label: "Publish", perm: PERM.pagePublish, why: "", icon: <UploadIcon className="size-4" />, run: () => send("publish", chosen) },
    { key: "unpublish", label: "Unpublish", perm: PERM.pageUnpublish, why: "", icon: <ExternalLinkIcon className="size-4" />, run: () => send("unpublish", chosen) },
    {
      key: "move",
      label: "Move",
      perm: PERM.pageMove,
      why: movable ? "" : "Pages can only be moved together if they are of the same type.",
      icon: <MoveIcon className="size-4" />,
      run: () => {
        setInDialog(chosen);
        setMoving(true);
      },
    },
    {
      key: "delete",
      label: "Delete",
      perm: PERM.pageDelete,
      why: "",
      icon: <TrashIcon className="size-4" />,
      run: () => {
        setInDialog(chosen);
        setDeleting(true);
      },
    },
  ];
  const usable = actions.filter((a) => can(a.perm));

  // Actions from scripts share the busy state, so that only one action runs at a time.
  const targetOf = (r: PageRow): ActionTarget => ({ id: r.id, label: r.title || "page", type: r.type, live: r.live });
  const toolbar: ActionQuery = {
    resource: "pages",
    place: "toolbar",
    targets: chosen.map(targetOf),
    refresh: () => void invalidateApi("/pages"),
  };
  const registered = useActionItems(useActions(toolbar), () => actionContext("pages", "toolbar", toolbar.targets, toolbar), {
    onRunning: setBusy,
    onResults: (results) => report(results as BulkResult[]),
  });

  return (
    <>
      {chosen.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2 rounded-xl border border-border bg-surface-secondary px-3 py-2">
          <span className="text-sm font-medium">
            {chosen.length} selected
          </span>
          {usable.map((a) => (
            // HeroUI's Button takes no title, so the wrapper carries the reason.
            <span key={a.key} className="inline-flex" title={a.why || undefined}>
              <Button
                size="sm"
                variant={a.key === "delete" ? "danger-soft" : "secondary"}
                isPending={busy === a.key}
                isDisabled={busy !== "" || !!a.why}
                onPress={() => void a.run()}
              >
                {a.icon}
                {a.label}
              </Button>
            </span>
          ))}
          <ActionControls
            layout="buttons"
            variant="secondary"
            groupDisabled={busy !== ""}
            actions={registered}
          />
          <Button size="sm" variant="ghost" onPress={() => setSelected(new Set())}>
            Clear
          </Button>
        </div>
      )}

      <ListTable
        label="Pages"
        rows={loaded}
        error={error}
        id={(r) => r.id}
        nothing={nothing}
        columns={[
          {
            key: "select",
            title: (
              <Checkbox
                {...checkboxProps}
                aria-label="Select every page of this list"
                isSelected={allSelected}
                isIndeterminate={someSelected}
                onChange={() => setSelected(allSelected ? new Set() : new Set(rows.map((r) => r.id)))}
              >
                <Tick />
              </Checkbox>
            ),
            min: 44,
            cell: (r) => (
              <Checkbox
                {...checkboxProps}
                aria-label={`Select ${r.title || "page"}`}
                isSelected={selected.has(r.id)}
                onChange={(on) => {
                  const next = new Set(selected);
                  if (on) next.add(r.id);
                  else next.delete(r.id);
                  setSelected(next);
                }}
              >
                <Tick />
              </Checkbox>
            ),
          },
          {
            title: "Title",
            min: 220,
            names: true,
            cell: (r) => (
              <>
                <span className="flex flex-wrap items-baseline gap-x-3">
                  <LinkButton to={"/pages/" + r.id} className="font-medium">
                    {r.title || "(untitled)"}
                  </LinkButton>
                  {r.numchild > 0 && (
                    <Link to={`/pages?section=${r.id}`} className="inline-flex items-center text-xs text-accent hover:underline">
                      {count(r.numchild, "page")}
                      <ChevronRightIcon className="size-3.5" />
                    </Link>
                  )}
                </span>
                {r.location && <MutedText className="block text-xs">{r.location}</MutedText>}
              </>
            ),
          },
          { title: "Type", min: 140, className: "text-muted", cell: (r) => r.type_label },
          {
            title: "Address",
            min: 180,
            className: "text-muted",
            cell: (r) =>
              r.live && r.url ? (
                <ExternalLink href={r.url} className="break-all hover:text-accent hover:underline" title="Open the page">
                  {r.url}
                </ExternalLink>
              ) : (
                <span className="break-all">{r.url || "Not on any site"}</span>
              ),
          },
          { title: "Status", cell: (r) => <PageStatus live={r.live} changed={r.has_unpublished_changes} review={r.review} /> },
        ]}
        actions={(r) => (
          <>
            <RowActions
              resource="pages"
              target={targetOf(r)}
              isDisabled={busy !== ""}
              onRunning={setBusy}
              onResults={(results) => setFailures(refused(results as BulkResult[]))}
            />
            {r.takes_pages && (
              <Allowed perm={PERM.pageCreate}>
                <IconLink to={`/pages/new?parent=${r.id}`} label={`Add a page under ${r.title || "this page"}`} icon={<PlusIcon className="size-4" />} />
              </Allowed>
            )}
            <EditLink to={`/pages/${r.id}`} name={r.title || "page"} perm={PERM.pageEdit} />
          </>
        )}
      />

      {moving && (
        <MoveDialog
          pages={inDialog}
          busy={busy === "move"}
          onClose={() => setMoving(false)}
          onMove={(parent) => send("move", inDialog, { parent })}
        />
      )}

      <ConfirmDialog
        title={`Delete ${inDialog.length} page${inDialog.length === 1 ? "" : "s"}?`}
        body={
          <>
            <strong>{andList(inDialog.map((p) => p.title || "(untitled)"), 5)}</strong> will be removed from the site, with everything below {inDialog.length === 1 ? "it" : "them"}. This cannot be undone.
          </>
        }
        confirmLabel="Delete"
        isOpen={deleting}
        onOpenChange={setDeleting}
        action={() => send("delete", inDialog).then(() => undefined)}
      />

      {failures.length > 0 && (
        <Modal isOpen onOpenChange={() => setFailures([])}>
          <Modal.Backdrop>
            <Modal.Container placement="center" size="md">
              <Modal.Dialog>
                <Modal.Header>
                  <Modal.Heading>Some pages were left alone</Modal.Heading>
                  <Modal.CloseTrigger aria-label="Close" />
                </Modal.Header>
                <Modal.Body className="space-y-2 p-4">
                  {failures.map((f) => (
                    <div key={f.id} className="rounded-lg border border-border px-3 py-2 text-sm">
                      <span className="block font-medium">{f.title || `Page #${f.id}`}</span>
                      <span className="block text-xs text-danger">{f.error}</span>
                    </div>
                  ))}
                </Modal.Body>
                <Modal.Footer className="flex justify-end p-4">
                  <Button variant="primary" onPress={() => setFailures([])}>
                    Close
                  </Button>
                </Modal.Footer>
              </Modal.Dialog>
            </Modal.Container>
          </Modal.Backdrop>
        </Modal>
      )}
    </>
  );
}

// MoveDialog asks where the pages go. It leaves out the pages and everything below them.
function MoveDialog({
  pages,
  busy,
  onClose,
  onMove,
}: {
  pages: PageRow[];
  busy: boolean;
  onClose: () => void;
  onMove: (parent: number) => Promise<boolean>;
}) {
  const only = { exclude: pages.map((p) => p.id), childType: pages[0].type };
  const choices = (d: ListData) => pageChoices(d, { parentOf: pages[0].type_label });
  const top = useApiQuery<ListData>(pagesBrowsePath(0, 1, only)).data;
  return (
    <ChooseModal
      open
      onOpenChange={onClose}
      noun="page"
      heading={`Move ${count(pages.length, "page")}`}
      actionLabel="Move here"
      actionPending={busy}
      list={{
        path: (q, page) => pagesPath(q, page, only),
        items: choices,
        table: true,
        browse: {
          path: (parent, page) => pagesBrowsePath(parent, page, only),
          items: choices,
          rootLabel: "All pages",
        },
      }}
      topLevel={top?.takes_pages ? { value: 0, label: "Top level", hint: "Not inside any other page" } : undefined}
      emptyHint={<span className="mt-1 block">There is nowhere to move this to.</span>}
      onPick={onMove}
    />
  );
}
