import { useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Button, Checkbox, Modal, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import type { PageRow } from "../types";
import {
  actionContext,
  actionsFor,
  askConfirm,
  invokeAction,
  useActions,
  useExtras,
  useRegistry,
  type ActionPlace,
  type ActionSpec,
  type ActionSpecBase,
  type ActionTarget,
} from "../extensions";
import { ActionControls } from "../extension-actions";
import { pageBrowseChoices, pageChoices, pagesBrowsePath, pagesPath } from "../blocks/chooserdata";
import { ChooseModal } from "../blocks/chooser-modal";
import { hasPermission, PERM, useAuth } from "../auth";
import { useToast } from "../toast";
import {
  ActionButton,
  EmptyState,
  ErrorBanner,
  ExternalLink,
  IconAction,
  IconLink,
  LinkButton,

  MutedText,
  PageHeader,
  RevisionStatus,
  TableSurface,
} from "../ui";
import { ChevronRightIcon, ExternalLinkIcon, MoveIcon, PagesIcon, PencilIcon, PlusIcon, TrashIcon, UploadIcon } from "../icons";
import { humanizeContentType } from "../format";
import { useDocumentTitle } from "../hooks";

type ListData = { rows: PageRow[]; crumbs?: { label: string; url?: string; last?: boolean }[] };

// One level of the page tree (Wagtail explorer style): the top level shows the
// top-level pages, `?section=<id>` drills into a page's children.
export function PagesListPage() {
  const [params] = useSearchParams();
  const section = params.get("section");

  // One level of the tree is one URL, so each level is its own cached answer
  // (see query.tsx): drilling in and coming back paints from the cache.
  const { data, error: loadError, refetch } = useApiQuery<ListData>(`/pages${section ? `?parent_id=${section}` : ""}`);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load pages") : "";
  const message = failed === dismissed ? "" : failed;

  const crumbs = data?.crumbs ?? [];
  const sectionCrumb = crumbs.length > 0 ? crumbs[crumbs.length - 1] : undefined;
  useDocumentTitle(section ? `Pages · ${sectionCrumb?.label ?? "section"}` : "Pages");

  const addChildPath = section ? `/pages/new?parent=${section}` : "/pages/new";

  return (
    <div>
      <PageHeader
        title="Pages"
        description={section && sectionCrumb ? `Browsing inside “${sectionCrumb.label}”` : "Everything published on the site, organised as a tree."}
        crumbs={crumbs.length > 1 ? crumbs : undefined}
      >
        <ActionButton to={addChildPath} icon={<PlusIcon className="size-4" />}>
          New page
        </ActionButton>
      </PageHeader>

      {message && (
        <ErrorBanner onDismiss={() => setDismissed(message)}>
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}
      
      {data && data.rows.length === 0 && (
        <EmptyState
          icon={<PagesIcon className="size-5" />}
          title={section ? "This section has no pages yet" : "No pages yet"}
          description={
            section
              ? "Pages created here appear under this section in the tree."
              : "Create your first page — a homepage or a section to hold other pages."
          }
          action={
            <ActionButton to={addChildPath} icon={<PlusIcon className="size-4" />}>
              {section ? "Add a page here" : "Add a page"}
            </ActionButton>
          }
        />
      )}

      {data && data.rows.length > 0 && (
        // The section is the key: drilling into another level is another set of
        // pages, so the selection starts empty rather than pointing at rows that
        // are no longer listed.
        <PagesTable key={section ?? "root"} rows={data.rows} section={section} addChildPath={addChildPath} />
      )}
    </div>
  );
}

// BulkResult is one bulk action's answer for one page (Go: api_pages_bulk.go).
// `ok` is what the page got; `error` says why not when it did not.
type BulkResult = { id: number; title: string; ok: boolean; error?: string; message?: string };

// How the toolbar's answer names each action: `past` finishes "3 pages …",
// `done` finishes "could not be …".
const VERB: Record<string, { past: string; done: string }> = {
  publish: { past: "published", done: "published" },
  unpublish: { past: "unpublished", done: "unpublished" },
  delete: { past: "deleted", done: "deleted" },
  move: { past: "moved", done: "moved" },
};

// PagesAction is one entry of the bulk toolbar: what it does, the permission it
// needs, and — for the one action that does not apply to every selection — why it
// does not apply here, which the button explains while it is disabled.
type PagesAction = {
  key: string;
  label: string;
  perm: string;
  // Set when the action cannot be used for the current selection. The button
  // stays, disabled, and this is what hovering it says.
  why: string;
  icon: React.ReactNode;
  run: (ids: number[]) => Promise<void>;
};

// checkboxProps is how every selection box on this screen is built: its own
// state, with slot={null} so React Aria's table context stays out of it. The
// table's own selection API marks the header indeterminate and never marks a
// row, and a checkbox inside its table must opt out of the slot to be told
// anything else.
const checkboxProps = { slot: null } as const;

// The list of pages with its selection column and the toolbar that acts on the
// selection. A row action stays what it was; selecting rows is how the same
// things are done to several pages at once.
function PagesTable({ rows, section, addChildPath }: { rows: PageRow[]; section: string | null; addChildPath: string }) {
  const { user } = useAuth();
  const toast = useToast();
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState("");
  const [moving, setMoving] = useState(false);
  const [failures, setFailures] = useState<BulkResult[] | null>(null);

  const can = (perm: string) => hasPermission(user, perm);

  // Sends one action for the whole selection and reports what happened to each
  // page: the API answers per page, so one page that cannot be done does not
  // hide the rest.
  async function send(action: string, ids: number[], extra?: Record<string, unknown>): Promise<BulkResult[]> {
    setBusy(action);
    try {
      const answer = await api.post<{ results: BulkResult[] }>("/pages/bulk", { action, ids, ...extra });
      const results = answer.results ?? [];
      const failed = results.filter((r) => !r.ok);
      const done = results.length - failed.length;
      // The tree changed shape: this level, every other level and the pickers
      // that read the flat index are all out of date.
      await invalidateApi("/pages");
      if (done > 0) toast("ok", `${done} page${done === 1 ? "" : "s"} ${VERB[action].past}`);
      if (failed.length > 0) {
        toast("err", `${failed.length} page${failed.length === 1 ? "" : "s"} could not be ${VERB[action].done}`);
        setFailures(failed);
      }
      // What is left selected is what did not get done and is still on this
      // level, so a second attempt is one click rather than re-picking the
      // pages that failed.
      const here = new Set(rows.map((r) => r.id));
      setSelected(new Set(failed.map((r) => r.id).filter((id) => here.has(id))));
      return failed;
    } catch (e) {
      toast("err", e instanceof ApiError ? e.message : "The action failed");
      // The request never got an answer, so nothing was done and everything
      // stays selected: the selection is the list of pages that still need it.
      return [];
    } finally {
      setBusy("");
    }
  }

  const ids = [...selected];
  // Moving is the one action whose destination has to accept every page, so it
  // is offered only for a selection of one type. Publishing, deleting and the
  // rest do not care.
  const types = new Set(rows.filter((r) => selected.has(r.id)).map((r) => r.type));
  const movable = types.size === 1;
  const allSelected = rows.length > 0 && ids.length >= rows.length;
  const someSelected = ids.length > 0 && !allSelected;

  // Move is not a button that acts on its own: it opens the dialog that asks
  // where the pages go, and the dialog is what sends it. One destination has to
  // accept every page, so it is available only for a selection of one type; with
  // mixed types it stays in the toolbar, disabled, and says why.
  const actions: PagesAction[] = [
    { key: "publish", label: "Publish", perm: PERM.pagePublish, why: "", icon: <UploadIcon className="size-4" />, run: (ids) => send("publish", ids).then(() => undefined) },
    { key: "unpublish", label: "Unpublish", perm: PERM.pageUnpublish, why: "", icon: <ExternalLinkIcon className="size-4" />, run: (ids) => send("unpublish", ids).then(() => undefined) },
    {
      key: "move",
      label: "Move",
      perm: PERM.pageMove,
      why: movable ? "" : "Pages can only be moved together if they are of the same type.",
      icon: <MoveIcon className="size-4" />,
      run: async () => setMoving(true),
    },
    { key: "delete", label: "Delete", perm: PERM.pageDelete, why: "", icon: <TrashIcon className="size-4" />, run: (ids) => send("delete", ids).then(() => undefined) },
  ];
  const usable = actions.filter((a) => can(a.perm));

  // Actions a script registered (see extensions.tsx). They run inside the
  // toolbar's own busy state and report into the same per-page failure panel,
  // so one action runs at a time whichever side registered it.
  const reg = useRegistry();
  const helpers = useExtras();
  const selectedPages: ActionTarget[] = rows
    .filter((r) => selected.has(r.id))
    .map((r) => ({ id: r.id, label: r.title || "page", type: r.type, live: r.live }));
  const registered = useActions({ resource: "pages", place: "toolbar", targets: selectedPages });

  const runRegistered = (spec: ActionSpecBase, targets: ActionTarget[], place: ActionPlace) => async () => {
    if (!helpers) return;
    setBusy(spec.key);
    try {
      const results = await invokeAction(
        spec,
        actionContext(helpers, "pages", place, targets, { refresh: () => void invalidateApi("/pages") })
      );
      if (results) setFailures(results as BulkResult[]);
    } finally {
      setBusy("");
    }
  };

  return (
    <>
      {ids.length > 0 && (
        <div className="mb-3 flex flex-wrap items-center gap-2 rounded-xl border border-border bg-surface-secondary px-3 py-2">
          <span className="text-sm font-medium">
            {ids.length} selected
          </span>
          {usable.map((a) => (
            // The reason travels in a title on the wrapper: HeroUI's Button has
            // no title of its own, and a disabled button still shows the native
            // tooltip.
            <span key={a.key} className="inline-flex" title={a.why || undefined}>
              <Button
                size="sm"
                variant={a.key === "delete" ? "danger-soft" : "secondary"}
                isPending={busy === a.key}
                isDisabled={busy !== "" || !!a.why}
                onPress={() => void a.run(ids)}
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
            actions={registered.map(({ spec, why, disabled }) => {
              const ctx = helpers
                ? actionContext(helpers, "pages", "toolbar", selectedPages, { refresh: () => void invalidateApi("/pages") })
                : null;
              return {
                key: spec.key,
                label: spec.label,
                description: spec.description ?? "",
                reason: why,
                disabled,
                tone: spec.tone,
                question: ctx && !disabled ? askConfirm(spec, ctx) : "",
                confirmLabel: spec.confirmLabel,
                running: busy === spec.key,
                run: () => void runRegistered(spec, selectedPages, "toolbar")(),
              };
            })}
          />
          <Button size="sm" variant="ghost" onPress={() => setSelected(new Set())}>
            Clear
          </Button>
        </div>
      )}

      <TableSurface>
        <Table variant="secondary">
          <Table.ScrollContainer>
            <Table.Content aria-label="Pages">
              <Table.Header>
                <Table.Column style={{ width: "44px" }}>
                  <Checkbox
                    {...checkboxProps}
                    aria-label="Select every page on this level"
                    isSelected={allSelected}
                    isIndeterminate={someSelected}
                    onChange={() => (allSelected ? setSelected(new Set()) : setSelected(new Set(rows.map((r) => r.id))))}
                  >
                    <Checkbox.Content>
                      <Checkbox.Control>
                        <Checkbox.Indicator />
                      </Checkbox.Control>
                    </Checkbox.Content>
                  </Checkbox>
                </Table.Column>
                <Table.Column isRowHeader style={{ minWidth: "220px" }}>Title</Table.Column>
                <Table.Column style={{ minWidth: "140px" }}>Type</Table.Column>
                <Table.Column style={{ minWidth: "180px" }}>URL</Table.Column>
                <Table.Column>Status</Table.Column>
                <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
              </Table.Header>
              <Table.Body>
                {rows.map((r) => (
                  <Table.Row key={r.id}>
                    <Table.Cell>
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
                        <Checkbox.Content>
                          <Checkbox.Control>
                            <Checkbox.Indicator />
                          </Checkbox.Control>
                        </Checkbox.Content>
                      </Checkbox>
                    </Table.Cell>
                    <Table.Cell>
                      <span className="flex flex-wrap items-baseline gap-2">
                        <LinkButton to={"/pages/" + r.id} className="font-medium">
                          {r.title || "(untitled)"}
                        </LinkButton>
                        {r.numchild > 0 && (
                          <span className="text-xs text-muted">
                            {r.numchild} sub-page{r.numchild === 1 ? "" : "s"}
                          </span>
                        )}
                      </span>
                    </Table.Cell>
                    <Table.Cell className="text-muted">{humanizeContentType(r.type)}</Table.Cell>
                    <Table.Cell>
                      {r.live ? (
                        <ExternalLink href={r.url || "/"} className="text-muted hover:text-accent hover:underline" title="Open the live page">
                          {r.url || "/"}
                        </ExternalLink>
                      ) : (
                        <span className="text-muted">{r.url || "/"}</span>
                      )}
                    </Table.Cell>
                    <Table.Cell>
                      <RevisionStatus status={r.live ? (r.has_unpublished_changes ? "published + draft" : "published") : "draft"} />
                    </Table.Cell>
                    <Table.Cell style={{ textAlign: "right" }}>
                      <div className="flex items-center justify-end gap-1">
                        {r.numchild > 0 && (
                          <IconLink
                            to={`/pages?section=${r.id}`}
                            label={`Open this section (${r.numchild} page${r.numchild === 1 ? "" : "s"})`}
                            icon={<ChevronRightIcon className="size-4" />}
                          />
                        )}
                        <IconLink
                          to={`/pages/new?parent=${r.id}`}
                          label={`Add a page under ${r.title || "this page"}`}
                          icon={<PlusIcon className="size-4" />}
                        />
                        <IconLink to={`/pages/${r.id}`} label={`Edit ${r.title || "page"}`} icon={<PencilIcon className="size-4" />} />
                        <ActionControls
                          layout="row"
                          leading
                          groupDisabled={busy !== ""}
                          actions={
                            helpers
                              ? actionsFor(reg, {
                                  resource: "pages",
                                  place: "row",
                                  targets: [{ id: r.id, label: r.title || "page", type: r.type, live: r.live }],
                                  held: (perm?: string) => !perm || can(perm),
                                  helpers,
                                }).map(({ spec, why, disabled }) => ({
                                  key: spec.key,
                                  label: spec.label,
                                  description: spec.description ?? "",
                                  reason: why,
                                  disabled,
                                  tone: spec.tone,
                                  question: "",
                                  confirmLabel: spec.confirmLabel,
                                  running: busy === spec.key,
                                  run: () =>
                                    void runRegistered(
                                      spec,
                                      [{ id: r.id, label: r.title || "page", type: r.type, live: r.live }],
                                      "row"
                                    )(),
                                }))
                              : []
                          }
                        />
                        {r.live && (
                          <IconAction
                            label={`Open ${r.title || "page"} on the live site`}
                            icon={<ExternalLinkIcon className="size-4" />}
                            href={r.url || "/"}
                          />
                        )}
                      </div>
                    </Table.Cell>
                  </Table.Row>
                ))}
              </Table.Body>
            </Table.Content>
          </Table.ScrollContainer>
        </Table>
      </TableSurface>

      <MutedText className="mt-3">
        {rows.length} page{rows.length === 1 ? "" : "s"}
        {section ? " in this section" : " at the top level"}. Titles link to the editor; “+” adds a child page.
      </MutedText>

      {moving && (
        <MoveDialog
          ids={ids}
          busy={busy === "move"}
          onClose={() => setMoving(false)}
          onMove={async (parent) => {
            const failed = await send("move", ids, { parent });
            // A page the API refused leaves the dialog open, on the failures it
            // is already showing, so another destination is one click away.
            if (failed.length > 0) return;
            setMoving(false);
          }}
        />
      )}

      {failures && (
        <Modal isOpen onOpenChange={() => setFailures(null)}>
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
                  <Button variant="primary" onPress={() => setFailures(null)}>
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

// MoveDialog asks where a selection of pages goes: the same picker the page
// screens use, browsing the tree or searching it, with the pages being moved left
// out of every level along with everything below them. "Top level" is the top of
// the tree, which no listing returns as a row.
function MoveDialog({
  ids,
  busy,
  onClose,
  onMove,
}: {
  ids: number[];
  busy: boolean;
  onClose: () => void;
  onMove: (parent: number) => Promise<void>;
}) {
  const exclude = ids.length > 0 ? { exclude: ids } : undefined;
  return (
    <ChooseModal
      open
      onOpenChange={onClose}
      noun="page"
      heading={`Move ${ids.length} page${ids.length === 1 ? "" : "s"}`}
      actionLabel="Move here"
      actionPending={busy}
      list={{
        path: (q, page) => pagesPath(q, page, exclude),
        items: (d: { rows: PageRow[]; total: number }) => pageChoices(d),
        table: true,
        browse: {
          path: (parent) => pagesBrowsePath(parent, exclude),
          items: (d: { rows: PageRow[] }) => pageBrowseChoices(d),
          rootLabel: "All pages",
        },
      }}
      topLevel={{ value: 0, label: "Top level", hint: "Not inside any other page" }}
      emptyHint={<span className="mt-1 block">There is nowhere to move this to.</span>}
      onPick={(parent) => void onMove(parent)}
    />
  );
}
