import { memo, useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Button, Checkbox, Modal, Select } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { api, ApiError } from "../api";
import { Allowed, PERM, useCan } from "../auth";
import { ChooseModal } from "../blocks/chooser-modal";
import { pageChoices, pagesBrowsePath, pagesPath } from "../blocks/chooserdata";
import { ActionControls, RowActions, useActionItems } from "../action-buttons";
import { actionContext, useActions, useHasActions, type ActionQuery, type ActionTarget } from "../actions";
import { andList, count } from "../format";
import { reasonOf, useDocumentTitle, useFailure, useMedia } from "../hooks";
import { useListSearch } from "../list-address";
import { ChevronRightIcon, ChevronsUpDownIcon, CopyIcon, ExternalLinkIcon, EyeIcon, MoveIcon, PagesIcon, PencilIcon, PlusIcon, TrashIcon, UploadIcon } from "../icons";
import { type Column, EditLink, ListPager, ListSearch, ListTable, withoutNothing } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { sayDone, useDue } from "../schedule";
import { toast } from "../toast";
import type { Crumb, PageRow } from "../types";
import { BarButton, ButtonLink, ExternalLink, IconLink, TextLink } from "../buttons";
import { ConfirmDialog } from "../confirm";
import { EmptyState, FailureBanner, MutedText, PageHeader, PageStatus, Part, When } from "../ui";
import { SelectList, Tick } from "../form-layout";
import { AfterDeletion, PAGE_LISTS, questionOf, toastDeleted, TrashLink } from "../trash";
import { lossOf } from "../uses";
import { openOrder, PagesOrder } from "./pages-order";

type ListData = { rows: PageRow[]; total: number; takes_pages?: boolean; crumbs?: Crumb[] };

// What one can look for in a list. All but the first are about every page below this one, whatever its level.
const SHOWS = [
  { value: "", label: "Default" },
  { value: "changed", label: "Last changed first" },
  { value: "drafts", label: "Drafts" },
  { value: "waiting", label: "Waiting for review" },
  { value: "planned", label: "Planned" },
];
const NOTHING: Record<string, string> = {
  changed: "No pages here yet.",
  drafts: "No drafts here.",
  waiting: "Nothing waits for a review here.",
  planned: "Nothing is planned here.",
};
// The address of a page, below its title. Both are high enough for a finger.
const ADDRESS = "mt-0.5 -mb-1 block w-fit max-w-full min-w-6 truncate py-1 text-xs text-muted";

// One level of the page tree: the top level, or the pages below ?section=<id>.
export function PagesListPage() {
  const params = useSearchParams()[0];
  const [section, show] = [params.get("section") ?? "", params.get("show") ?? ""];
  // The key starts the search, the paging and the selection anew when another section opens.
  return <PagesLevel key={`${section} ${show}`} section={section} show={show} />;
}

function PagesLevel({ section, show }: { section: string; show: string }) {
  const [, setParams] = useSearchParams();
  const search = useListSearch();
  const { q, page } = search;
  const { data: answer, error, refetch, isPlaceholderData } = useApiQuery<ListData>((q ? pagesPath(q, page) : pagesBrowsePath(Number(section), page)) + (show && `&show=${show}`), {
    placeholderData: keepPreviousData,
  });
  const data = withoutNothing(answer, isPlaceholderData, q);
  const failure = useFailure(error, "Failed to load pages");
  useDue(data?.rows, refetch);
  const can = useCan();
  const mayEdit = can(PERM.pageEdit);
  const list = { ...search, total: answer?.total, isFromBefore: isPlaceholderData };

  // A search sends neither, so the last answer for the section is kept.
  const level = useRef<ListData>(undefined);
  if (data?.crumbs) level.current = data;
  const crumbs = level.current?.crumbs ?? [];
  const title = crumbs.length > 1 ? crumbs[crumbs.length - 1].label : "Pages";
  useDocumentTitle(title);

  const [ordering, setOrdering] = useState<number>(); // the screen that it begins with
  const [isOpening, setOpening] = useState(false);
  const wasOrdering = useRef(false);
  async function changeOrder() {
    setOpening(true);
    try {
      setOrdering(await openOrder(section, page));
      wasOrdering.current = true;
    } catch (err) {
      toast("err", reasonOf(err, "Failed to load pages"));
    } finally {
      setOpening(false);
    }
  }

  // Only the button that comes back after Done has the focus, not the one after each search.
  useEffect(() => {
    if (!ordering) wasOrdering.current = false;
  }, [ordering]);

  const newPage = level.current?.takes_pages && (
    <Allowed perm={PERM.pageCreate}>
      <ButtonLink to={section ? `/pages/new?parent=${section}` : "/pages/new"} icon={<PlusIcon className="size-4" />}>
        New page
      </ButtonLink>
    </Allowed>
  );
  return (
    <div>
      <PageHeader title={title} description={section ? undefined : "The pages of the site, as a tree."} crumbs={crumbs.length > 1 ? crumbs : undefined}>
        <TrashLink kind="page" perm={PERM.pageDelete} />
        {section && (
          <ButtonLink to={`/pages/${section}`} variant="outline" icon={mayEdit ? <PencilIcon className="size-4" /> : <EyeIcon className="size-4" />}>
            {mayEdit ? "Edit this page" : "Open this page"}
          </ButtonLink>
        )}
        {newPage}
      </PageHeader>
      {!ordering && <FailureBanner failure={failure} retry={refetch} />}
      {data && data.total === 0 && !q && !search.query && !show ? (
        <EmptyState
          icon={<PagesIcon className="size-5" />}
          title={section ? "No pages below this one yet" : "No pages yet"}
          description={section ? undefined : "Start with a home page. The other pages go below it."}
          action={newPage}
        />
      ) : ordering ? (
        <PagesOrder section={section} screen={ordering} onDone={() => setOrdering(undefined)} />
      ) : (
        <>
          <ListSearch
            list={list}
            placeholder="Search all pages by title"
            noun="page"
            action={
              data && data.total > 1 && !q && !search.query && !show && can(PERM.pageMove) && (
                <BarButton variant="outline" icon={<ChevronsUpDownIcon className="size-4" />} autoFocus={wasOrdering.current} isPending={isOpening} onPress={() => void changeOrder()}>
                  Change order
                </BarButton>
              )
            }
          >
            <Select
              aria-label="Show"
              className="w-52 shrink-0 max-sm:w-auto max-sm:min-w-0 max-sm:flex-1"
              value={show || "site"}
              onChange={(next) =>
                setParams((now) => {
                  const then = new URLSearchParams(now);
                  then.delete("page");
                  then.delete("show");
                  if (next !== "site") then.set("show", String(next));
                  return then;
                })
              }
            >
              <SelectList options={SHOWS.map((s) => ({ ...s, value: s.value || "site" }))} />
            </Select>
          </ListSearch>
          <PagesTable rows={data?.rows} error={error} nothing={data?.rows.length === 0 ? (q ? `No page matches “${q}”.` : NOTHING[show]) : undefined} />
          <ListPager list={list} />
        </>
      )}
    </div>
  );
}

type BulkResult = { id: number; title: string; ok: boolean; error?: string; trashed?: number; unscheduled?: string };

const DONE: Record<string, string> = { publish: "published", unpublish: "unpublished", delete: "deleted", move: "moved", duplicate: "duplicated" };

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

// sayAllDone is sayDone for several pages.
function sayAllDone(text: string, done: number, results: BulkResult[]) {
  const off = results.flatMap((r) => r.unscheduled ?? []);
  if (done === 1) return sayDone(text, off[0]);
  const who = off.length === done ? "They" : `${off.length} of them`;
  const words = off.length === 1 ? "One of them no longer goes live by itself." : `${who} no longer go live by themselves.`;
  toast("ok", text, { description: off.length > 0 ? words : undefined });
}

// Memoized: a letter in the search above it changes no row yet.
const PagesTable = memo(function PagesTable({ rows: loaded, error, nothing }: { rows?: PageRow[]; error: Error | null; nothing?: string }) {
  const rows = loaded ?? [];
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState("");
  const [moving, setMoving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [loss, setLoss] = useState("");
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
      // The server has no title for a page that somebody else has deleted.
      const titleOf = (id: number) => pages.find((p) => p.id === id)?.title || "(untitled)";
      const results = (answer.results ?? []).map((r) => ({ ...r, title: r.title || titleOf(r.id) }));
      const failed = report(results);
      const done = results.length - failed.length;
      await invalidateApi(...PAGE_LISTS);
      const text = `${count(done, "page")} ${DONE[action]}`;
      if (done > 0 && action === "delete") toastDeleted(text, results, ...PAGE_LISTS);
      else if (done > 0) sayAllDone(text, done, results);
      if (failed.length > 0) toast("err", `${count(failed.length, "page")} could not be ${DONE[action]}`);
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
  // What visitors see stays when the group may not take it offline. Of several pages, the others go.
  const allLive = chosen.every((r) => r.live);
  const allSelected = rows.length > 0 && chosen.length === rows.length;
  const someSelected = chosen.length > 0 && !allSelected;

  const actions: PagesAction[] = [
    { key: "publish", label: "Publish", perm: PERM.pagePublish, why: "", icon: <UploadIcon className="size-4" />, run: () => send("publish", chosen) },
    { key: "unpublish", label: "Unpublish", perm: PERM.pageUnpublish, why: "", icon: <ExternalLinkIcon className="size-4" />, run: () => send("unpublish", chosen) },
    {
      key: "move",
      label: "Move",
      perm: PERM.pageMove,
      why: !movable ? "Pages can only be moved together if they are of the same type." : allLive && !can(PERM.pagePublish) ? "Your group may not change the address of published pages." : "",
      icon: <MoveIcon className="size-4" />,
      run: () => {
        setInDialog(chosen);
        setMoving(true);
      },
    },
    { key: "duplicate", label: "Duplicate", perm: PERM.pageCreate, why: "", icon: <CopyIcon className="size-4" />, run: () => send("duplicate", chosen) },
    {
      key: "delete",
      label: "Delete",
      perm: PERM.pageDelete,
      why: allLive && !can(PERM.pageUnpublish) ? "Your group may not take published pages offline." : "",
      icon: <TrashIcon className="size-4" />,
      run: async () => {
        setInDialog(chosen);
        setBusy("delete");
        setLoss(await lossOf("page", `/pages/uses?ids=${chosen.map((p) => p.id)}`, chosen.length === 1 ? "it" : "them"));
        setBusy("");
        setDeleting(true);
      },
    },
  ];
  const usable = actions.filter((a) => can(a.perm));
  const isNarrow = useMedia("(width < 40rem)"); // where they would fill four lines

  // Actions from scripts share the busy state, so that only one action runs at a time.
  const targetOf = (r: PageRow): ActionTarget => ({ id: r.id, label: r.title || "page", type: r.type, live: r.live });
  const toolbar: ActionQuery = {
    resource: "pages",
    place: "toolbar",
    targets: chosen.map(targetOf),
    refresh: () => void invalidateApi("/pages"),
  };
  const registered = useActionItems(useActions(toolbar), () => actionContext(toolbar), {
    onRunning: setBusy,
    onResults: (results) => report(results as BulkResult[]),
  });
  const canAct = useHasActions("pages", "toolbar") || usable.length > 0; // or there is nothing to select them for
  const boxes: Column<PageRow> = {
    title: (
      <Checkbox
        aria-label="Select all pages of this list"
        isSelected={allSelected}
        isIndeterminate={someSelected}
        onChange={() => setSelected(allSelected ? new Set() : new Set(rows.map((r) => r.id)))}
      >
        <Tick>
          <span className="hidden text-xs font-medium text-muted @max-[40rem]:inline">Select all</span>
        </Tick>
      </Checkbox>
    ),
    leads: true,
    cell: (r) => (
      <Checkbox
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
  };

  return (
    <>
      <p role="status" className="sr-only">
        {chosen.length > 0 && `${chosen.length} selected. What to do with them comes before the list.`}
      </p>
      {chosen.length > 0 && (
        <Part label="Selected pages" className="sticky top-16 z-10 low:top-2 mb-3 flex flex-wrap items-center gap-2 rounded-xl border border-border bg-surface-secondary px-3 py-2 shadow-sm lg:top-2">
          <span className="text-sm font-medium">
            {chosen.length} selected
          </span>
          {isNarrow ? (
            <ActionControls
              layout="row"
              of="the selected pages"
              groupDisabled={busy !== ""}
              actions={registered}
              own={usable.map(({ key, label, icon, why, run }) => ({ label, icon, why, isDanger: key === "delete", onPress: () => void run() }))}
            />
          ) : (
            <>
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
              <ActionControls layout="buttons" variant="secondary" groupDisabled={busy !== ""} actions={registered} />
            </>
          )}
          <Button size="sm" variant="ghost" onPress={() => setSelected(new Set())}>
            Clear
          </Button>
        </Part>
      )}

      <ListTable
        label="Pages"
        rows={loaded}
        error={error}
        id={(r) => r.id}
        nothing={nothing}
        columns={[
          ...(canAct ? [boxes] : []),
          {
            title: "Title",
            names: true,
            className: "w-full @min-[40rem]:max-w-0", // what the others leave
            cell: (r) => (
              <>
                <span className="flex flex-wrap items-baseline gap-x-3">
                  <TextLink to={"/pages/" + r.id} className="-my-0.5 py-0.5 font-medium">
                    {r.title || "(untitled)"}
                  </TextLink>
                  {r.numchild > 0 && (
                    <Link to={`/pages?section=${r.id}`} className="-my-1 inline-flex items-center py-1 text-xs text-accent-soft-foreground hover:underline">
                      {count(r.numchild, "page")}
                      <ChevronRightIcon className="size-3.5" />
                    </Link>
                  )}
                </span>
                {r.live && r.link ? (
                  <ExternalLink href={r.link} className={`${ADDRESS} hover:text-accent-soft-foreground hover:underline`} title={`Open ${r.url}`}>
                    {r.url}
                  </ExternalLink>
                ) : (
                  <span className={ADDRESS} title={r.url}>
                    {r.url || r.location || "Not on any site"}
                  </span>
                )}
              </>
            ),
          },
          { title: "Type", className: "whitespace-nowrap text-muted", cell: (r) => r.type_label },
          {
            title: "Changed",
            className: "whitespace-nowrap text-muted",
            cell: ({ changed }) => changed && <When {...changed} />,
          },
          { title: "Status", cell: (r) => <PageStatus live={r.live} changed={r.has_unpublished_changes} review={r.review} schedule={r.schedule} /> },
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
        title={
          inDialog.length === 1
            ? questionOf(inDialog[0].title || "(untitled)", inDialog[0].numchild > 0 ? " and everything below it" : "")
            : `Delete ${count(inDialog.length, "page")}${inDialog.some((p) => p.numchild > 0) ? " and everything below them" : ""}?`
        }
        body={<AfterDeletion it={inDialog.length === 1 ? (inDialog[0].numchild > 0 ? "it all" : "it") : "them"}>{loss}</AfterDeletion>}
        confirmLabel="Delete"
        isOpen={deleting}
        onOpenChange={setDeleting}
        action={() => send("delete", inDialog).then(() => undefined)}
      />

      {failures.length > 0 && (
        <Modal isOpen onOpenChange={() => setFailures([])}>
          <Modal.Backdrop>
            <Modal.Container placement="center" size="md">
              <Modal.Dialog aria-describedby="left-alone">
                <Modal.Header>
                  <Modal.Heading>Some pages were left alone</Modal.Heading>
                  <Modal.CloseTrigger aria-label="Close" />
                </Modal.Header>
                <Modal.Body id="left-alone" className="space-y-2 p-4">
                  {failures.map((f) => (
                    <div key={f.id} className="rounded-lg border border-border px-3 py-2 text-sm">
                      <span className="block font-medium">{f.title}</span>
                      <span className="block text-xs text-danger-soft-foreground">{f.error}</span>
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
});

// MoveDialog asks where the pages go. It leaves out the pages and everything below them.
export function MoveDialog({
  pages,
  heading = `Move ${count(pages.length, "page")}`,
  intro,
  actionLabel = "Move here",
  busy,
  onClose,
  onMove,
}: {
  pages: Pick<PageRow, "id" | "type" | "type_label">[];
  heading?: string;
  intro?: string;
  actionLabel?: string;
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
      heading={heading}
      toolbar={intro && <MutedText>{intro}</MutedText>}
      actionLabel={actionLabel}
      actionPending={busy}
      list={{
        path: (q, page) => pagesPath(q, page, only),
        items: choices,
        browse: { path: (parent, page) => pagesBrowsePath(parent, page, only), items: choices },
      }}
      topLevel={top?.takes_pages ? { value: 0, label: "Top level", hint: "Not inside any other page" } : undefined}
      emptyHint={<span className="mt-1 block">There is nowhere to move this to.</span>}
      onPick={onMove}
    />
  );
}
