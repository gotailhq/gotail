import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, ButtonGroup, Card, Chip, Description, Dropdown, Label, Tabs } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field, fieldSections } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { Crumb, FieldView } from "../types";
import { ActionButton, ConfirmAction, Crumbs, ErrorBanner, ExternalButton, ExternalLink, FormActionBar, FormSection, PageHeader, UnsavedChangesDialog } from "../ui";
import { ChevronDownIcon, ExternalLinkIcon, HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { pageItemPath } from "../blocks/chooserdata";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";
import { publish as publishEvent, Slot } from "../extensions";
import { FormActions } from "../extension-actions";

type EditData = {
  page: { id: number; path: string; type: string; live: boolean; has_unpublished_changes?: boolean; breadcrumbs: Crumb[] };
  fields: FieldView[];
};

// tabsOf groups the fields by tab, in order. The open tab is not in the URL, because
// unsaved edits block every navigation (useUnsavedChanges).
function tabsOf(fields: FieldView[]): FieldTab[] {
  const tabs: FieldTab[] = [];
  for (const field of fields) {
    // A field without a tab joins the first one.
    const name = field.tab || tabs[0]?.name || "";
    const existing = tabs.find((t) => t.name === name);
    if (existing) existing.fields.push(field);
    else tabs.push({ name, fields: [field] });
  }
  return tabs;
}

type FieldTab = { name: string; fields: FieldView[] };

// The gap in pixels above the tab strip when a tab switch scrolls back to it.
const TAB_STRIP_GAP = 12;

// The key gives each page a fresh editor. The router reuses the element, so the open tab
// and a dismissed error would otherwise carry over to the next page.
export function PageEditRoute() {
  const { id } = useParams();
  return <PageEditPage key={id} />;
}

export function PageEditPage() {
  const { id } = useParams();
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const [dismissed, setDismissed] = useState("");
  const [openTab, setOpenTab] = useState("");
  // The tab strip, and the scroll position before a tab switch.
  const strip = useRef<HTMLDivElement>(null);
  const wasAt = useRef<number | null>(null);
  // The tab with a field that the last failed save blamed.
  const [blamedTab, setBlamedTab] = useState("");

  // A shorter tab can clamp the scroll position and leave the tab strip above the screen.
  // Scroll back to it only then: an unchanged position means no clamp.
  useLayoutEffect(() => {
    const before = wasAt.current;
    wasAt.current = null;
    if (before === null) return;
    // Read the strip first: it forces the layout the clamp happens in.
    const top = strip.current?.getBoundingClientRect().top;
    if (window.scrollY === before) return;
    if (top !== undefined && top < 0) window.scrollBy(0, top - TAB_STRIP_GAP);
  }, [openTab]);

  // Always switch tabs with showTab: the effect above needs the position it records.
  function showTab(name: string) {
    wasAt.current = window.scrollY;
    setOpenTab(name);
  }

  const { data, error: loadError } = useApiQuery<EditData>(`/pages/${id}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the page") : error;
  const message = failed === dismissed ? "" : failed;

  // This page cannot be chosen in its own blocks, where it would link to itself.
  const form = useFormState(data?.fields ?? [], { excludePageId: Number(id) || 0 });
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  const title = data?.page.breadcrumbs.length ? data.page.breadcrumbs[data.page.breadcrumbs.length - 1].label : "Edit page";
  useDocumentTitle(title);

  // Memoized, because a new object would refill the header slot on every keystroke.
  const headerCtx = useMemo(() => ({ pageId: Number(id), type: data?.page.type }), [id, data?.page.type]);

  const { data: own } = useApiQuery<{ rows: { id: number; url?: string }[] }>(pageItemPath(Number(id) || 0), { enabled: !!id });
  const publicPath = own?.rows[0]?.url;
  const isLive = !!data?.page.live;

  async function save() {
    if (!data || busy) return;
    if (!form.dirty) {
      // Save stays enabled, because HeroUI's disabled style is hard to read.
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    try {
      await api.put(`/pages/${id}`, formPayload(data.fields, form));
      toast("ok", "Draft saved");
      publishEvent("save", { id, type: data.page.type, data: { ...form.values } });
      form.reset();
      setBlamedTab("");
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
      // Publish acts on the stored draft, so save unsaved edits first.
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
      // No form.reset(): unsaved edits survive taking the page offline.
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
  const activeTab = tabs.some((t) => t.name === openTab) ? openTab : tabs[0]?.name ?? "";

  // openBlamedTab opens the tab with a field that the API refused.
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
        <Slot name="page.header" ctx={headerCtx} />
      </PageHeader>

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      {/* The panels stay mounted while hidden, so that their editors keep their state.
          index.css hides them (.tabs__panel[inert]). */}
      <Tabs className="max-w-3xl" variant="secondary" selectedKey={activeTab} onSelectionChange={(key) => showTab(String(key))}>
        {/* Tabs.ListContainer must be a direct child of Tabs: HeroUI styles the variant
            with a child selector. */}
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
            <FormActions
              resource="pages"
              targets={[{ id: Number(id), label: title, type: data.page.type, live: isLive }]}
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
        {/* Unsaved edits enable Publish too, because it saves them first. */}
        <ButtonGroup size="sm">
          <Button type="button" isPending={busy} onPress={save}>
            Save draft
          </Button>
          <Dropdown>
            <Button
              type="button"
              size="sm"
              className="gotail-menu-trigger"
              aria-label="Publishing actions"
              isDisabled={busy}
            >
              <ButtonGroup.Separator className="gotail-group-separator" />
              <ChevronDownIcon className="gotail-menu-chevron size-3.5 sm:size-4" />
            </Button>
            <Dropdown.Popover placement="bottom end">
              <Dropdown.Menu aria-label="Publishing actions">
                <Dropdown.Item
                  id="publish"
                  textValue={isLive ? "Republish" : "Publish"}
                  isDisabled={page.live && !page.has_unpublished_changes && !form.dirty}
                  onAction={publish}
                  className="flex flex-col items-start gap-1"
                >
                  <Label>{isLive ? "Republish" : "Publish"}</Label>
                  <Description>Saves the draft and puts it on the live site.</Description>
                </Dropdown.Item>
                {page.live ? (
                  <Dropdown.Item
                    id="unpublish"
                    textValue="Unpublish"
                    onAction={unpublish}
                    className="flex flex-col items-start gap-1"
                  >
                    <Label>Unpublish</Label>
                    <Description>Takes the page off the live site, keeping the draft.</Description>
                  </Dropdown.Item>
                ) : null}
              </Dropdown.Menu>
            </Dropdown.Popover>
          </Dropdown>
        </ButtonGroup>
      </FormActionBar>

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
