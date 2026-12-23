import { useLayoutEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, ButtonGroup, Card, Chip, Description, Dropdown, Label, Tabs } from "@heroui/react";
import { api, ApiError } from "../api";
import { PERM, useCan } from "../auth";
import { ChangesDialog } from "../changes";
import { invalidateApi, useApiQuery } from "../query";
import { Field, fieldSections } from "../fields";
import { useFormState } from "../formstate";
import { NoteDialog, ReviewBanner } from "../review";
import type { Crumb, FieldView, PageRow, Review } from "../types";
import { ActionButton, ConfirmAction, ExternalButton, ExternalLink, FailureBanner, FormActionBar, FormSection, FormSkeleton, LoadFailure, MutedText, PageHeader, PageStatus, UnsavedChangesDialog } from "../ui";
import { ChevronDownIcon, ChevronRightIcon, ExternalLinkIcon, HistoryIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges, useFailure } from "../hooks";
import { publish as publishEvent, Slot, type FormScope } from "../extensions";
import { FormActions, ScopedForm } from "../extension-actions";
import { SEE_ONLY } from "../record-form";

// version names the content, so that an approval is about what the reviewer has seen.
type EditData = { page: PageRow; crumbs: Crumb[]; fields: FieldView[]; version: string; review: Review | null };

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

export function PageEditPage() {
  const { id } = useParams();
  const can = useCan();
  const readOnly = !can(PERM.pageEdit);
  const [busy, setBusy] = useState(false);
  const [comparing, setComparing] = useState(false);
  const [asking, setAsking] = useState<"submit" | "send-back" | null>(null);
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

  const { data, error, refetch } = useApiQuery<EditData>(`/pages/${id}`);
  const failure = useFailure(null, "");

  // This page cannot be chosen in its own blocks, where it would link to itself.
  const form = useFormState(data?.fields ?? [], { excludePageId: Number(id) || 0, readOnly });
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  const title = data?.page.title || "Page";
  const list = data?.crumbs.at(-2)?.url ?? "/pages";
  useDocumentTitle(title);

  // Memoized, because a new object would refill the header slot on every keystroke.
  const headerCtx = useMemo(() => ({ pageId: Number(id), type: data?.page.type }), [id, data?.page.type]);

  const publicPath = data?.page.url;
  const isLive = !!data?.page.live;

  async function save() {
    if (!data || busy || readOnly) return;
    if (!form.hasEdits()) {
      // Save stays enabled, because HeroUI's disabled style is hard to read.
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      await form.submit((body) => api.put(`/pages/${id}`, body));
      toast("ok", "Draft saved");
      publishEvent("save", { id, type: data.page.type, data: form.data });
      setBlamedTab("");
      await invalidateApi("/pages");
    } catch (err) {
      failure.show(err, "Failed to save the draft");
      if (err instanceof ApiError) openBlamedTab(err.fields);
    } finally {
      setBusy(false);
    }
  }

  // act changes the state of the stored draft, so unsaved edits are saved first.
  async function act(path: string, done: string, body?: (version: string) => unknown) {
    if (!data) return;
    setBusy(true);
    failure.clear();
    try {
      let version = data.version;
      if (form.hasEdits()) ({ version } = await form.submit((edited) => api.put<{ version: string }>(`/pages/${id}`, edited)));
      await api.post(`/pages/${id}/${path}`, body?.(version) ?? {});
      toast("ok", done);
      setBlamedTab("");
    } finally {
      await invalidateApi("/pages", "/reviews"); // also after a refusal: the draft may be saved
      setBusy(false);
    }
  }
  const refused = (fallback: string) => (err: unknown) => {
    failure.show(err, fallback);
    if (err instanceof ApiError) openBlamedTab(err.fields);
  };
  const publish = () => act("publish", isLive ? "Changes published" : "Page published").catch(refused("Failed to publish"));
  const unpublish = () => act("unpublish", "Page unpublished").catch(refused("Failed to unpublish"));
  const approve = () => act("approve", "Approved and published", (version) => ({ version })).catch(refused("Failed to approve"));
  const withdraw = () => act("withdraw", "Review withdrawn").catch(refused("Failed to withdraw"));

  async function del() {
    if (!data) return;
    await api.del(`/pages/${id}`);
    toast("ok", "Page deleted");
    guard.allow();
    await invalidateApi("/pages");
    nav(list);
  }

  if (!data) {
    return (
      <div>
        <PageHeader title={title} crumbs={[{ label: "Pages", url: "/pages" }, { label: title }]} />
        {error ? <LoadFailure error={error} noun="page" back="/pages" retry={refetch} /> : <FormSkeleton />}
      </div>
    );
  }

  const { page, fields, review } = data;
  const offersUnpublish = page.live && can(PERM.pageUnpublish);
  const upToDate = page.live && !page.has_unpublished_changes && !form.dirty;
  const publishLabel = page.live ? "Publish changes" : "Publish";
  const maySubmit = !readOnly && review?.status !== "waiting" && !upToDate;

  const tabs = tabsOf(fields);
  const activeTab = tabs.some((t) => t.name === openTab) ? openTab : tabs[0]?.name ?? "";

  const scope: FormScope = {
    resource: "pages",
    targets: [{ id: Number(id), label: title, type: page.type, live: isLive }],
    data: form.data,
    save: readOnly ? undefined : save,
  };

  // openBlamedTab opens the tab with a field that the API refused.
  function openBlamedTab(names: string[]) {
    const tab = tabs.find((t) => t.fields.some((f) => names.includes(f.name)));
    setBlamedTab(tab?.name ?? "");
    if (tab) showTab(tab.name);
  }

  return (
    <div>
      <PageHeader
        title={title}
        crumbs={data.crumbs}
        description={
          <span className="inline-flex flex-wrap items-center gap-x-1.5">
            {page.type_label} ·
            {isLive && publicPath ? (
              <ExternalLink href={publicPath} className="inline-flex items-center gap-1 text-accent hover:underline">
                {publicPath}
                <ExternalLinkIcon className="size-3.5" />
              </ExternalLink>
            ) : (
              <span>{publicPath || "Not on any site"}</span>
            )}
          </span>
        }
      >
        <PageStatus live={page.live} review={review?.status} />
        {page.has_unpublished_changes && (
          <button type="button" title="See what publishing would change" onClick={() => setComparing(true)} className="cursor-pointer rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
            <Chip color="warning" variant="soft">
              Unpublished changes
              <ChevronRightIcon className="size-3" />
            </Chip>
          </button>
        )}
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
        <Slot name="page.header" ctx={headerCtx} />
      </PageHeader>

      <FailureBanner failure={failure} />
      {review && (
        <ReviewBanner
          review={review}
          busy={busy}
          on={{ see: () => setComparing(true), submit: () => setAsking("submit"), withdraw, approve, sendBack: () => setAsking("send-back") }}
        />
      )}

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
          <ScopedForm id="page-form" scope={scope}>
            <Card.Content>
              {readOnly && <MutedText className="mb-5 block">{SEE_ONLY}</MutedText>}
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
          </ScopedForm>
        </Card>
      </Tabs>

      <FormActionBar
        hint={readOnly ? undefined : form.dirty ? "Unsaved edits — Ctrl/⌘+S saves the draft." : "Ctrl/⌘+S saves the draft."}
        secondary={
          <>
            {isLive && publicPath && (
              <ExternalButton href={publicPath} variant="ghost" icon={<ExternalLinkIcon className="size-4" />}>
                View page
              </ExternalButton>
            )}
            <ActionButton to={`/pages/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
              History
            </ActionButton>
            <FormActions {...scope} />
          </>
        }
        destructive={
          can(PERM.pageDelete) && (
            <ConfirmAction
              title="Delete this page?"
              body={
                <>
                  <strong>{title}</strong> {page.numchild > 0 && "and everything below it "}will be removed from the site. This cannot be undone.
                </>
              }
              label="Delete"
              confirmLabel="Delete page"
              icon={<TrashIcon className="size-4" />}
              action={del}
            />
          )
        }
      >
        {readOnly ? (
          <>
            {can(PERM.pagePublish) && (
              <Button type="button" isPending={busy} isDisabled={upToDate} onPress={publish}>
                {publishLabel}
              </Button>
            )}
            {offersUnpublish && (
              <Button type="button" variant="outline" isDisabled={busy} onPress={unpublish}>
                Unpublish
              </Button>
            )}
          </>
        ) : (
          <ButtonGroup size="sm">
            <Button type="button" isPending={busy} onPress={save}>
              Save draft
            </Button>
            {(can(PERM.pagePublish) || offersUnpublish) && (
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
                    {can(PERM.pagePublish) ? (
                      <Dropdown.Item
                        id="publish"
                        textValue={publishLabel}
                        isDisabled={upToDate}
                        onAction={publish}
                        className="flex flex-col items-start gap-1"
                      >
                        <Label>{publishLabel}</Label>
                        <Description>Saves the draft and puts it on the site.</Description>
                      </Dropdown.Item>
                    ) : null}
                    {maySubmit && can(PERM.pagePublish) ? (
                      <Dropdown.Item id="submit" textValue="Submit for review" onAction={() => setAsking("submit")} className="flex flex-col items-start gap-1">
                        <Label>Submit for review</Label>
                        <Description>Somebody else looks at it before it is published.</Description>
                      </Dropdown.Item>
                    ) : null}
                    {offersUnpublish ? (
                      <Dropdown.Item
                        id="unpublish"
                        textValue="Unpublish"
                        onAction={unpublish}
                        className="flex flex-col items-start gap-1"
                      >
                        <Label>Unpublish</Label>
                        <Description>Takes the page off the site and keeps the draft.</Description>
                      </Dropdown.Item>
                    ) : null}
                  </Dropdown.Menu>
                </Dropdown.Popover>
              </Dropdown>
            )}
          </ButtonGroup>
        )}
        {maySubmit && !can(PERM.pagePublish) && (
          <Button size="sm" variant="secondary" isDisabled={busy} onPress={() => setAsking("submit")}>
            Submit for review
          </Button>
        )}
        <ActionButton to={list} variant="outline">
          Back
        </ActionButton>
      </FormActionBar>

      {comparing && (
        <ChangesDialog
          path={`/pages/${id}/revisions/diff?from=published&to=current`}
          title="Not published yet"
          note={`This is what publishing would change on the site.${form.dirty ? " Your unsaved edits are not in it." : ""}`}
          same="The saved draft is the same as the published page."
          onClose={() => setComparing(false)}
        />
      )}
      {asking === "submit" && (
        <NoteDialog
          title="Submit for review?"
          text="A reviewer sees the page on the dashboard, and publishes it or sends it back. You can go on editing."
          label="Note for the reviewer (optional)"
          confirmLabel="Submit"
          onClose={() => setAsking(null)}
          action={(note) => act("submit", "Submitted for review", () => ({ note }))}
        />
      )}
      {asking === "send-back" && (
        <NoteDialog
          title="Send it back?"
          text={`${review?.submitted_by || "The author"} sees your comment on the page and can submit it again.`}
          label="What has to change"
          confirmLabel="Send back"
          required
          onClose={() => setAsking(null)}
          action={(comment) => act("send-back", "Sent back", () => ({ comment }))}
        />
      )}
      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
