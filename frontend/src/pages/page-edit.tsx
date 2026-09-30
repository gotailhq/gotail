import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card, Chip, Tabs } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field, fieldSections } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { Crumb, FieldView } from "../types";
import { ActionButton, ConfirmAction, Crumbs, ErrorBanner, ExternalButton, ExternalLink, FormActionBar, FormSection, PageHeader, UnsavedChangesDialog } from "../ui";
import { ExternalLinkIcon, HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { pageItemPath } from "../blocks/chooserdata";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";
import { ExtensionIcon, invokePageAction, publish as publishEvent, Slot, useExtras, usePageActions, type PageRef } from "../extensions";

type EditData = {
  page: { id: number; path: string; type: string; live: boolean; has_unpublished_changes?: boolean; breadcrumbs: Crumb[] };
  fields: FieldView[];
};

// The fields arrive in the order the editor should read them, each marked with
// the tab it belongs to (FieldView.tab). Tabs are the framework's split — what
// the page says, and how it is found — and the first one opens; a page type's own
// panels are sections inside Content, not tabs.
//
// The open tab is component state rather than a query parameter on purpose: the
// editor blocks navigation while there are unsaved edits (useUnsavedChanges), and
// a tab that moved the URL would trip that guard on every click.
function tabsOf(fields: FieldView[]): FieldTab[] {
  const tabs: FieldTab[] = [];
  for (const field of fields) {
    // A field with no tab joins the first one rather than inventing a tab of its
    // own, which is what keeps a form that declares nothing on one panel.
    const name = field.tab || tabs[0]?.name || "";
    const existing = tabs.find((t) => t.name === name);
    if (existing) existing.fields.push(field);
    else tabs.push({ name, fields: [field] });
  }
  return tabs;
}

type FieldTab = { name: string; fields: FieldView[] };

// How much of the tab strip to leave above a tab that was just opened: enough for
// the strip to read as being at the top of the view, not so much that it looks
// like the editor scrolled itself somewhere at random (see the layout effect in
// PageEditPage).
const TAB_STRIP_GAP = 12;

// The editor's view state — which tab is open, which sections are folded, an error
// that was dismissed — belongs to the page being edited, and the router hands the
// same element to every page. Mounted once and reused, it carried that state
// across: opening the parent page from a breadcrumb (or from the tree, or a
// chooser) opened on whichever tab the page you left was on. The key is what makes
// each page a fresh editor; a page you come back to still has its cached form, so
// nothing is refetched.
export function PageEditRoute() {
  const { id } = useParams();
  return <PageEditPage key={id} />;
}

export function PageEditPage() {
  const { id } = useParams();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const [openTab, setOpenTab] = useState("");
  // The tab strip, and where the page was before a tab was clicked (see the layout
  // effect below).
  const strip = useRef<HTMLDivElement>(null);
  const wasAt = useRef<number | null>(null);
  // The tab a failed save pointed at, marked until the next attempt: the editor
  // has already switched to it, and the mark says why.
  const [blamedTab, setBlamedTab] = useState("");

  // Switching tabs changes how tall the page is, and Promote is a fraction of
  // Content: if the editor is scrolled past the new tab's height the browser clamps
  // the scroll position, which drops them at the bottom of a form whose tab strip is
  // now off the top of the screen — with no sign of which tab they landed on. When
  // that happens, the strip is brought back into view and the new tab starts under
  // it.
  //
  // Only then. Where the page was before the click is remembered so that this can
  // tell a clamp apart from a switch that moved nobody: the browser clamps at the
  // layout the panel swap causes, so a scroll position that has not changed means
  // the reader is still where they were reading, and scrolled to the strip for them
  // would be a jump — which is exactly what this is supposed to prevent.
  useLayoutEffect(() => {
    const before = wasAt.current;
    wasAt.current = null;
    if (before === null) return;
    // Read the strip first: it forces the layout the clamp happens in.
    const top = strip.current?.getBoundingClientRect().top;
    if (window.scrollY === before) return;
    if (top !== undefined && top < 0) window.scrollBy(0, top - TAB_STRIP_GAP);
  }, [openTab]);

  // showTab is how the open tab changes: it notes where the page is, which is what
  // the effect above needs to tell a clamp from a switch that moved nobody.
  function showTab(name: string) {
    wasAt.current = window.scrollY;
    setOpenTab(name);
  }

  // The id is the cache key: opening another page is another query, and the one
  // for this page is still there when the editor comes back to it.
  const { data, error: loadError } = useApiQuery<EditData>(`/pages/${id}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the page") : error;
  const message = failed === dismissed ? "" : failed;

  // The page being edited is kept out of every page chooser inside its own
  // blocks: pointing a page at itself is a loop, and it is the one page an
  // editor is sure to find in the picker.
  const form = useFormState(data?.fields ?? [], { excludePageId: Number(id) || 0 });
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  // Ctrl/Cmd+S saves the draft without leaving the keyboard.
  useSaveShortcut(save);

  const title = data?.page.breadcrumbs.length ? data.page.breadcrumbs[data.page.breadcrumbs.length - 1].label : "Edit page";
  useDocumentTitle(title);

  // What a page-header listener is given. It holds nothing that changes per
  // keystroke, so filling the header does not rebuild it while someone types.
  const headerCtx = useMemo(() => ({ pageId: Number(id), type: data?.page.type }), [id, data?.page.type]);

  // The page's own URL, asked for by id rather than read out of a whole-tree
  // index: one row is what the preview needs.
  const { data: own } = useApiQuery<{ rows: { id: number; url?: string }[] }>(pageItemPath(Number(id) || 0), { enabled: !!id });
  const publicPath = own?.rows[0]?.url;
  // The wording follows the page's own state, not the form's: a page that is
  // already live is being published over, so the action reads "Republish"
  // whether or not there are pending changes. Pending changes decide only
  // whether the button is enabled.
  const isLive = !!data?.page.live;

  async function save() {
    if (!data || busy) return;
    if (!form.dirty) {
      // The button stays enabled so the primary action never looks broken
      // (HeroUI fades a disabled solid button to near-illegible); say so
      // instead of silently doing nothing.
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    try {
      await api.put(`/pages/${id}`, formPayload(data.fields, form));
      toast("ok", "Draft saved");
      // The stored values are what a listener cares about, so this is published
      // before the form is reset.
      publishEvent("save", { id, type: data.page.type, data: { ...form.values } });
      form.reset();
      setBlamedTab("");
      // Refreshes live/has_unpublished_changes so the action bar stays accurate,
      // and the listings the page now appears in.
      await invalidateApi("/pages");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save the draft");
      if (err instanceof ApiError) openBlamedTab(err.fields);
    } finally {
      setBusy(false);
    }
  }

  async function publish() {
    if (!data) return;
    setBusy(true);
    try {
      // Publish acts on the stored draft, so unsaved edits are saved first —
      // otherwise "Publish" would silently ship the older revision.
      if (form.dirty) {
        await api.put(`/pages/${id}`, formPayload(data.fields, form));
      }
      await api.post(`/pages/${id}/publish`, undefined);
      toast("ok", isLive ? "Page republished" : "Page published");
      form.reset();
      setBlamedTab("");
      await invalidateApi("/pages");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to publish");
      if (err instanceof ApiError) openBlamedTab(err.fields);
    } finally {
      setBusy(false);
    }
  }

  async function unpublish() {
    if (!data) return;
    setBusy(true);
    try {
      await api.post(`/pages/${id}/unpublish`, undefined);
      toast("ok", "Page unpublished");
      // Deliberately no form.reset(): unsaved edits must survive taking the
      // page offline, since unpublishing does not touch the stored draft.
      await invalidateApi("/pages");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to unpublish");
    } finally {
      setBusy(false);
    }
  }

  async function del() {
    if (!data) return;
    await api.del(`/pages/${id}`);
    toast("ok", "Page deleted");
    guard.allow();
    // The tree and its listings no longer hold this page.
    await invalidateApi("/pages");
    nav("/pages");
  }

  if (loadError && !data) {
    return (
      <div>
        <ErrorBanner>{failed}</ErrorBanner>
        <ActionButton to="/pages" variant="outline">
          Back to pages
        </ActionButton>
      </div>
    );
  }
  if (!data) return null;

  const { page, fields } = data;

  const tabs = tabsOf(fields);
  // A tab named in openTab that no longer exists (another page type, a reload)
  // falls back to the first one rather than rendering nothing.
  const activeTab = tabs.some((t) => t.name === openTab) ? openTab : tabs[0]?.name ?? "";

  // openBlamedTab looks at the fields the API blamed and opens the tab they are
  // in — the whole point of a structured refusal, since that field may be behind
  // a tab the editor is not looking at.
  function openBlamedTab(names: string[]) {
    const tab = tabs.find((t) => t.fields.some((f) => names.includes(f.name)));
    setBlamedTab(tab?.name ?? "");
    if (tab) showTab(tab.name);
  }

  return (
    <div>
      <Crumbs crumbs={page.breadcrumbs} />

      <PageHeader
        title={title}
        description={
          publicPath !== undefined ? (
            <span className="inline-flex items-center gap-1.5">
              Public URL
              <ExternalLink href={publicPath || "/"} className="inline-flex items-center gap-1 font-mono text-accent hover:underline">
                {publicPath || "/"}
                <ExternalLinkIcon className="size-3.5" />
              </ExternalLink>
            </span>
          ) : undefined
        }
      >
        {page.live ? <Chip color="success" variant="soft">Live</Chip> : <Chip color="warning" variant="soft">Draft</Chip>}
        {page.has_unpublished_changes && <Chip color="warning" variant="soft">Unpublished changes</Chip>}
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
        {/* A place a script can add to (see extensions.tsx). */}
        <Slot name="page.header" ctx={headerCtx} />
      </PageHeader>

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      {/* The tabs sit between the header and the card, the way Wagtail's do: a
          small strip naming the two halves of the page, with the card below
          holding whichever one is open. The panels are mounted even while
          unselected, so the StreamField and rich-text editors inside them keep
          their state — a caret, a drag, focus — across a tab click; CSS hides the
          unselected ones (see .tabs__panel[inert] in index.css). */}
      <Tabs className="max-w-3xl" variant="secondary" selectedKey={activeTab} onSelectionChange={(key) => showTab(String(key))}>
        {/* Nothing may sit between the tabs root and its list container: the
            variant is styled with a direct-child selector
            (.tabs--secondary > .tabs__list-container), so a wrapper of our own
            would quietly take the variant away. The ref is for the switching
            correction above. */}
        <Tabs.ListContainer ref={strip} className="mb-3 w-fit">
          <Tabs.List aria-label="Page fields">
            {tabs.map((tab) => (
              <Tabs.Tab key={tab.name} id={tab.name}>
                {tab.name}
                {blamedTab === tab.name && (
                  <span className="text-danger" title="Needs attention">
                    {" "}
                    ●
                  </span>
                )}
                <Tabs.Indicator />
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </Tabs.ListContainer>

        <Card className={form.dirty ? "max-w-3xl border-accent" : "max-w-3xl"}>
          <form
            id="page-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content>
              {tabs.map((tab) => (
                <Tabs.Panel key={tab.name} id={tab.name} shouldForceMount>
                  {fieldSections(tab.fields).map((section, i) => (
                    <FormSection key={i} title={section.title}>
                      {section.fields.map((f) => (
                        <Field key={f.name} field={f} form={form} />
                      ))}
                    </FormSection>
                  ))}
                </Tabs.Panel>
              ))}
            </Card.Content>
          </form>
        </Card>
      </Tabs>

      <FormActionBar
        hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves the draft." : "Ctrl/⌘+S saves the draft."}
        secondary={
          <>
            {publicPath !== undefined && (
              <ExternalButton href={publicPath || "/"} variant="ghost" icon={<ExternalLinkIcon className="size-4" />}>
                View live
              </ExternalButton>
            )}
            <ActionButton to={`/pages/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
              Revisions
            </ActionButton>
            <EditorActions
              id={Number(id)}
              type={data.page.type}
              title={title}
              live={isLive}
              data={form.values}
              save={save}
            />
          </>
        }
        destructive={
          <ConfirmAction
            title="Delete this page?"
            body={
              <>
                <strong>{title}</strong> and everything under it will be removed from the site. This cannot be undone.
              </>
            }
            label="Delete"
            confirmLabel="Delete page"
            icon={<TrashIcon className="size-4" />}
            action={del}
          />
        }
      >
        <Button type="button" isPending={busy} onPress={save}>
          Save draft
        </Button>
        {/* A live page can both publish new draft changes and go offline; an
            unpublished page only has Publish. Publishing with nothing pending is
            a no-op, so it stays disabled in that case. Unsaved edits enable it:
            publish saves them first. */}
        <Button
          type="button"
          variant="outline"
          isDisabled={busy || (page.live && !page.has_unpublished_changes && !form.dirty)}
          onPress={publish}
        >
          {isLive ? "Republish" : "Publish"}
        </Button>
        {page.live && (
          <Button type="button" variant="outline" isDisabled={busy} onPress={unpublish}>
            Unpublish
          </Button>
        )}
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}

// EditorActions renders the actions a script registered for the page editor. It is
// a component of its own so the registry hooks live in one place, and it keeps its
// own busy state: the framework's Save and Publish stay usable while a script's
// action runs.
function EditorActions({
  id,
  type,
  title,
  live,
  data,
  save,
}: {
  id: number;
  type: string;
  title: string;
  live: boolean;
  data: Record<string, unknown>;
  save: () => Promise<void>;
}) {
  const refs = useMemo<PageRef[]>(() => [{ id, type, title, live }], [id, type, title, live]);
  const actions = usePageActions("editor", refs);
  const helpers = useExtras();
  const [running, setRunning] = useState("");
  if (!helpers || actions.length === 0) return null;
  return (
    <>
      {actions.map(({ spec, why, disabled }) => (
        <span key={spec.key} className="inline-flex" title={why || undefined}>
          <Button
            type="button"
            size="sm"
            variant="tertiary"
            isPending={running === spec.key}
            isDisabled={running !== "" || disabled}
            onPress={() => {
              setRunning(spec.key);
              void invokePageAction(spec, {
                ...helpers,
                place: "editor",
                pages: refs,
                refresh: () => {},
                data,
                save,
              }).finally(() => setRunning(""));
            }}
          >
            <ExtensionIcon className="size-4" />
            {spec.label}
          </Button>
        </span>
      ))}
    </>
  );
}