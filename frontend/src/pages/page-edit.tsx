import { type FocusEvent, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { useLocation, useNavigate, useNavigationType, useParams } from "react-router-dom";
import { Button, ButtonGroup, Card, Chip, Description, Dropdown, Label, Separator, Tabs } from "@heroui/react";
import { api, ApiError } from "../api";
import { PERM, useCan } from "../auth";
import { ChangesDialog } from "../changes";
import { Asked, OthersNotice, useShared } from "../parallel";
import { afterSave, forgetApi, invalidateApi } from "../query";
import { EditedPage } from "../blocks/page-chooser";
import { Field, fieldSections } from "../fields";
import { slugify } from "../format";
import { PreviewPanel } from "../preview/panel";
import { usePreview } from "../preview/keeper";
import { load as loadControls } from "../lazy-controls";
import { NoteDialog, ReviewBanner } from "../review";
import { calledOff, hasFailed, noLonger, openReview, plannedAt, sayDone, ScheduleBanner, ScheduleDialog, useDue, useNews, useShownSchedule } from "../schedule";
import type { Crumb, FieldView, PageRow, Review } from "../types";
import { ButtonLink, ExternalButton, ExternalLink, ToggleAction } from "../buttons";
import { ConfirmAction, ConfirmDialog, UnsavedChangesDialog } from "../confirm";
import { FormActionBar, FormSection, FormSkeleton, ImagesNotice } from "../form-layout";
import { Gliding, LoadFailure, MutedText, PageHeader, PageStatus } from "../ui";
import { ChevronDownIcon, ChevronRightIcon, ExternalLinkIcon, EyeIcon, HistoryIcon } from "../icons";
import { toast } from "../toast";
import { backFromDeleted, sectionsAbove, withWayBack } from "../list-address";
import { useDocumentTitle, useFailure, useIsOpen } from "../hooks";
import { useSaveShortcut, useStillMay, useUnsavedChanges } from "../unsaved";
import { publish as publishEvent } from "../extensions";
import { Slot } from "../extension-hosts";
import type { FormScope } from "../actions";
import { FormActions, ScopedForm } from "../action-buttons";
import { SEE_ONLY } from "../record-form";
import { AfterDeletion, PAGE_LISTS, questionOf, toastDeleted, type Trashed } from "../trash";
import { lossOf } from "../uses";

type EditData = { page: PageRow; crumbs: Crumb[]; fields: FieldView[]; version: string; review: Review | null; preview: boolean; published: string | null };

// tabsOf groups the fields by tab, in order. The open tab is not in the URL, because
// unsaved edits block every navigation (useUnsavedChanges).
function tabsOf(fields: FieldView[]): FieldTab[] {
  const tabs: FieldTab[] = [];
  for (const field of fields) {
    const name = field.tab || tabs[0]?.name || "";
    const existing = tabs.find((t) => t.name === name);
    if (existing) existing.fields.push(field);
    else tabs.push({ name, fields: [field] });
  }
  return tabs;
}

type FieldTab = { name: string; fields: FieldView[] };

const COPY = "copy"; // says to the next screen that its page has just been made

const TAB_STRIP_GAP = 12;

export function PageEditPage() {
  const { id } = useParams();
  const can = useCan();
  const readOnly = !useStillMay(PERM.pageEdit);
  const [busy, setBusy] = useState(false);
  const [compared, setCompared] = useState<string>(); // the published version that the open comparison is with
  const [discarding, setDiscarding] = useState<string>(); // the version that the question is about
  const [asking, setAsking] = useState<"submit" | "send-back" | "schedule" | null>(null);
  const words = useRef({ submit: { current: "" }, sendBack: { current: "" } });
  const [openTab, setOpenTab] = useState("");
  // The tab strip, and the scroll position before a tab switch.
  const strip = useRef<HTMLDivElement>(null);
  const wasAt = useRef<number | null>(null);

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

  const { data, error, refetch, look, form, send, submit, others } = useShared<EditData>(
    `/pages/${id}`,
    "page",
    (d) => {
      const review = d && openReview(d);
      return {
        readOnly,
        reviews: review?.status === "waiting" && !review.own && (can(PERM.pageApprove) || can(PERM.pageReject)),
      };
    },
    calledOff
  );
  const state = [data?.page.live, data?.page.has_unpublished_changes, data?.published, data?.review?.status].join();
  const preview = usePreview(`/pages/${id}`, form, state, data);
  const failure = useFailure(null, "");
  const nav = useNavigate();
  const guard = useUnsavedChanges(() => form.dirty, form.leave);
  const schedule = useShownSchedule(data?.page, data?.published);
  const mine = useRef<string>(undefined); // the version that this account has saved, whatever somebody else has saved since
  useDue(data && [data.page], look);
  const news = useNews(data && { ...data, version: others.newer?.version ?? data.version }, busy);

  useSaveShortcut(save, busy, () => form.dirty);

  // A copy opens with its title marked: that is the first thing that somebody changes.
  const isOpen = useIsOpen();
  const isCopy = useLocation().state === COPY && useNavigationType() === "PUSH";
  useEffect(() => {
    if (!data || !isCopy) return;
    const field = document.querySelector<HTMLInputElement>("[data-field=title] input");
    field?.focus();
    field?.select();
  }, [!data]);

  // Before the page is online for the first time nobody can know its address. So that follows the title, unless somebody has typed a
  // slug of their own. It is on the other tab.
  const made = useRef(""); // the slug that goes with the title, as it was when somebody entered that field
  const isUnknown = data?.published === null && data.page.numchild === 0;
  const enterField = ({ target }: FocusEvent) => {
    const { title, slug } = form.values;
    if ((target as HTMLInputElement).name === "title") made.current = isUnknown && slug === (slugify(title) || made.current) ? slug : "";
  };
  const onValueChange = useCallback(
    (name: string, value: string) => {
      if (name === "title" && made.current) form.setValue("slug", slugify(value) || made.current); // a title in Chinese gives none
    },
    [form]
  );

  const title = data?.page.title || "Page";
  useDocumentTitle(title);

  // Memoized, because a new object would refill the header slot on every keystroke.
  const headerCtx = useMemo(() => ({ pageId: Number(id), type: data?.page.type }), [id, data?.page.type]);
  const edited = useMemo(() => ({ id: Number(id), above: sectionsAbove(data?.crumbs ?? []) }), [id, data?.crumbs]);

  const publicPath = data?.page.url;
  const link = data?.page.link;
  const isLive = !!data?.page.live;

  // saveDraft answers when the page was going to go live before this edit, whoever has set that. The answer of the server is the page itself.
  async function saveDraft(): Promise<string | undefined> {
    let sent = {};
    const saved = await submit((body, version) => api.put<{ version?: string; unscheduled?: string }>(`/pages/${id}${version}`, (sent = body)));
    mine.current = saved.version;
    publishEvent("save", { id, type: data!.page.type, data: { ...sent } });
    await afterSave(`/pages/${id}`, "/pages");
    return saved.unscheduled;
  }

  const say = (done: string, unscheduled?: string, mayGoLive = true, who?: string) =>
    sayDone(done, unscheduled, mayGoLive && can(PERM.pagePublish) ? { path: `/pages/${id}`, version: () => mine.current } : undefined, "", who);

  async function save() {
    if (!data || busy || readOnly) return;
    if (!form.dirty) {
      // Save stays enabled, because HeroUI's disabled style is hard to read.
      toast("ok", "No changes to save");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      say("Draft saved", await saveDraft());
    } catch (err) {
      refused("Failed to save the draft")(err);
    } finally {
      setBusy(false);
    }
  }

  // act changes the state of the page. What is about its content saves unsaved edits first.
  async function act<A extends { unscheduled?: string }>(path: string, done: string, body: unknown = {}, isAboutContent = true): Promise<A | undefined> {
    if (!data) return;
    setBusy(true);
    failure.clear();
    let unscheduled: string | undefined;
    const run = (version: string) => api.post<A>(`/pages/${id}/${path}${version}`, body);
    try {
      if (isAboutContent && form.dirty) unscheduled = await saveDraft();
      const answer = await send(run, isAboutContent);
      const goesLive = ["publish", "approve", "schedule"].includes(path);
      say(done, goesLive ? undefined : unscheduled ?? answer.unscheduled, path !== "send-back", path === "duplicate" ? "The original" : undefined);
      return answer;
    } catch (err) {
      if (unscheduled) say("Draft saved", unscheduled);
      throw err;
    } finally {
      await invalidateApi("/pages", "/reviews"); // also after a refusal: the draft may be saved
      setBusy(false);
    }
  }
  const refused = (fallback: string) => (err: unknown) => {
    failure.show(err, fallback);
    if (err instanceof ApiError) openBlamedTab(err.fields);
  };
  const closeDialog = () => {
    form.stop();
    setAsking(null);
  };
  const showInForm = (err: ApiError) => {
    setAsking(null);
    refused("")(err);
  };
  async function duplicate() {
    try {
      const copy = await act<{ id: number; unscheduled?: string }>("duplicate", "Page duplicated");
      if (copy && isOpen.current) nav(`/pages/${copy.id}`, { state: COPY });
    } catch (err) {
      refused("Failed to duplicate the page")(err);
    }
  }
  const publish = () => act("publish", isLive ? "Changes published" : "Page published").catch(refused("Failed to publish"));
  const unpublish = () => {
    mine.current = data?.version;
    return act("unpublish", "Page unpublished", {}, false).catch(refused("Failed to unpublish"));
  };
  const approve = () => act("approve", "Approved and published").catch(refused("Failed to approve"));
  const unschedule = () => act("unschedule", schedule && hasFailed(schedule) ? "Message dismissed" : "Schedule cancelled", {}, false).catch(refused("Failed to cancel the schedule"));
  // The dialog opens in one piece, once the control for a date is here.
  const askWhen = () => setAsking("schedule");
  const publishLater = () => void loadControls().then(askWhen, askWhen);
  const withdraw = () => act("withdraw", "Review withdrawn", {}, false).catch(refused("Failed to withdraw"));

  // Unsaved edits are edits of the draft, so they go with it. The question says so.
  async function discard() {
    setBusy(true);
    failure.clear();
    let unscheduled: string | undefined;
    try {
      // A newer one may have come in below the question. Nobody has said yes to that.
      ({ unscheduled } = await send(() => api.post<{ unscheduled?: string }>(`/pages/${id}/discard?version=${discarding}`)));
      form.discard();
      setCompared(undefined);
    } catch (err) {
      if (err instanceof Asked) return;
      throw err;
    } finally {
      await invalidateApi("/pages", "/reviews"); // the published version is in the form then
      setBusy(false);
    }
    say("Draft discarded", unscheduled, false); // there is nothing left that could go live
  }

  async function del() {
    if (!data) return;
    const gone = await api.del<Trashed>(`/pages/${id}`);
    toastDeleted("Page deleted", [gone], ...PAGE_LISTS);
    guard.allow();
    forgetApi(`/pages/${id}`);
    void invalidateApi(...PAGE_LISTS);
    nav(backFromDeleted(data.crumbs));
  }

  if (!data) {
    return (
      <div>
        <PageHeader title={title} crumbs={[{ label: "Pages", url: "/pages" }, { label: title }]} />
        {error ? <LoadFailure error={error} noun="page" back="/pages" retry={refetch} /> : <FormSkeleton />}
      </div>
    );
  }

  const { page, fields } = data;
  const review = openReview(data);
  const offersUnpublish = page.live && can(PERM.pageUnpublish);
  const offersDiscard = !readOnly && page.live && !!page.has_unpublished_changes;
  const isAboutPublishing = can(PERM.pagePublish) || offersUnpublish || offersDiscard;
  const menuName = isAboutPublishing ? "Publishing actions" : "More actions";
  const upToDate = page.live && !page.has_unpublished_changes && !form.dirty;
  const publishLabel = page.live ? "Publish changes" : "Publish";
  const planned = plannedAt(page);
  const maySubmit = !readOnly && !planned && review?.status !== "waiting" && !upToDate;
  const published = data.published ?? "never";
  const compare = () => setCompared(published);

  const tabs = tabsOf(fields);
  const activeTab = tabs.some((t) => t.name === openTab) ? openTab : tabs[0]?.name ?? "";

  const scope: FormScope = {
    resource: "pages",
    form,
    read: () => ({ targets: [{ id: Number(id), label: title, type: page.type, live: isLive }], data: { ...form.values } }),
    save: readOnly ? undefined : save,
  };

  // What somebody can do besides publishing who may not edit the page.
  const besidesPublishing = readOnly && (
    <>
      {can(PERM.pagePublish) && !upToDate && (
        <Button size="sm" type="button" variant="outline" isDisabled={busy} onPress={publishLater}>
          Publish later
        </Button>
      )}
      {offersUnpublish && (
        <Button size="sm" type="button" variant="outline" isDisabled={busy} onPress={unpublish}>
          Unpublish
        </Button>
      )}
    </>
  );

  function openBlamedTab(names: string[]) {
    const tab = tabs.find((t) => t.fields.some((f) => names.includes(f.name)));
    if (tab) showTab(tab.name);
  }

  return (
    <div>
      <PageHeader
        title={title}
        unsaved={form.dirty}
        crumbs={withWayBack(data.crumbs)}
        description={
          <span className="inline-flex flex-wrap items-center gap-x-1.5">
            {page.type_label} ·
            {isLive && link ? (
              <ExternalLink href={link} className="inline-flex items-center gap-1 text-accent-soft-foreground hover:underline">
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
        {page.has_unpublished_changes && !review && ( // a review is about them, and its banner shows them
          <button type="button" title="See what publishing would change" onClick={compare} className="cursor-pointer rounded-full focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus">
            <Chip color="warning" variant="soft">
              Unpublished changes
              <ChevronRightIcon className="size-3 max-[21rem]:hidden" />
            </Chip>
          </button>
        )}
        <Slot name="page.header" ctx={headerCtx} />
      </PageHeader>

      <p role="status" className="sr-only">
        {news}
      </p>
      <Gliding>
        {review && (
          <ReviewBanner
            review={review}
            busy={busy}
            on={{ see: compare, submit: () => setAsking("submit"), withdraw, approve, sendBack: () => setAsking("send-back") }}
          />
        )}
      </Gliding>
      <Gliding>{schedule && <ScheduleBanner schedule={schedule} page={page} busy={busy} on={{ publish, change: publishLater, cancel: unschedule }} />}</Gliding>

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
                {tab.fields.some((f) => failure.of(f.name)) && (
                  <span className="text-danger-soft-foreground" title="Needs attention">
                    <span aria-hidden="true"> ●</span>
                    <span className="sr-only">, needs attention</span>
                  </span>
                )}
                <Tabs.Indicator />
              </Tabs.Tab>
            ))}
          </Tabs.List>
        </Tabs.ListContainer>

        <Card className={form.dirty ? "max-w-3xl border-accent" : "max-w-3xl"}>
          <ScopedForm id="page-form" scope={scope}>
            <Card.Content onFocus={enterField}>
              {readOnly && <MutedText className="mb-5 block">{SEE_ONLY}</MutedText>}
              <EditedPage.Provider value={edited}>
                {tabs.map((tab) => (
                  <Tabs.Panel key={tab.name} id={tab.name} shouldForceMount>
                    {fieldSections(tab.fields).map((section, i) => (
                      <FormSection key={i} title={section.title}>
                        {section.fields.map((f) => (
                          <Field key={f.name} field={f} form={form} onValueChange={onValueChange} refusal={failure.of(f.name)} />
                        ))}
                      </FormSection>
                    ))}
                  </Tabs.Panel>
                ))}
              </EditedPage.Provider>
            </Card.Content>
          </ScopedForm>
        </Card>
      </Tabs>

      <FormActionBar
        folds
        failure={failure}
        notice={
          <>
            <OthersNotice others={others} />
            <ImagesNotice form={form} />
          </>
        }
        hint={readOnly ? undefined : form.dirty ? "Unsaved edits — Ctrl/⌘+S saves the draft." : "Ctrl/⌘+S saves the draft."}
        secondary={
          <>
            <span className="bar-in-menu">{besidesPublishing}</span>
            {isLive && link && (
              <ExternalButton href={link} variant="ghost" icon={<ExternalLinkIcon className="size-4" />}>
                View page
              </ExternalButton>
            )}
            <ButtonLink to={`/pages/${id}/revisions`} variant="tertiary" icon={<HistoryIcon className="size-4" />}>
              History
            </ButtonLink>
            <FormActions {...scope} />
          </>
        }
        destructive={
          can(PERM.pageDelete) && (!isLive || can(PERM.pageUnpublish)) && ( // or the server refuses it
            <ConfirmAction
              title={questionOf(title, page.numchild > 0 ? " and everything below it" : "")}
              body={async () => <AfterDeletion it={page.numchild > 0 ? "it all" : "it"}>{await lossOf("page", `/pages/uses?ids=${id}`)}</AfterDeletion>}
              confirmLabel="Delete page"
              action={del}
            />
          )
        }
      >
        {readOnly ? (
          <>
            {can(PERM.pagePublish) && (
              <Button size="sm" type="button" isPending={busy} isDisabled={upToDate} onPress={publish}>
                {publishLabel}
              </Button>
            )}
            <span className="bar-in-line contents">{besidesPublishing}</span>
          </>
        ) : (
          <ButtonGroup size="sm">
            <Button type="button" isPending={busy} onPress={save}>
              Save draft
            </Button>
            {(isAboutPublishing || can(PERM.pageCreate)) && (
              <Dropdown>
                <Button
                  type="button"
                  size="sm"
                  className="gotail-menu-trigger"
                  aria-label={menuName}
                  isDisabled={busy}
                >
                  <ButtonGroup.Separator />
                  <ChevronDownIcon className="gotail-menu-chevron size-3.5 sm:size-4" />
                </Button>
                <Dropdown.Popover placement="bottom end">
                  <Dropdown.Menu aria-label={menuName}>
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
                    {can(PERM.pagePublish) ? (
                      <Dropdown.Item id="schedule" textValue="Publish later" isDisabled={upToDate} onAction={publishLater} className="flex flex-col items-start gap-1">
                        <Label>Publish later</Label>
                        <Description>Saves the draft and publishes it at a set time.</Description>
                      </Dropdown.Item>
                    ) : null}
                    {maySubmit && can(PERM.pagePublish) ? (
                      <Dropdown.Item id="submit" textValue="Submit for review" onAction={() => setAsking("submit")} className="flex flex-col items-start gap-1">
                        <Label>Submit for review</Label>
                        <Description>Somebody else looks at it before it is published.</Description>
                      </Dropdown.Item>
                    ) : null}
                    {offersDiscard ? (
                      <Dropdown.Item id="discard" textValue="Discard draft" onAction={() => setDiscarding(data.version)} className="flex flex-col items-start gap-1">
                        <Label>Discard draft</Label>
                        <Description>Goes back to the version that visitors see.</Description>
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
                    {isAboutPublishing && can(PERM.pageCreate) ? <Separator /> : null}
                    {can(PERM.pageCreate) ? (
                      <Dropdown.Item id="duplicate" textValue="Duplicate" onAction={duplicate} className="flex flex-col items-start gap-1">
                        <Label>Duplicate</Label>
                        <Description>Saves the draft and opens a copy of the page.</Description>
                      </Dropdown.Item>
                    ) : null}
                  </Dropdown.Menu>
                </Dropdown.Popover>
              </Dropdown>
            )}
          </ButtonGroup>
        )}
        {maySubmit && !can(PERM.pagePublish) && (
          <Button size="sm" variant="secondary" aria-label="Submit for review" isDisabled={busy} onPress={() => setAsking("submit")}>
            <span>
              Submit<span className="bar-long"> for review</span>
            </span>
          </Button>
        )}
        {data.preview && (
          <ToggleAction isOn={preview.isOpen} icon={<EyeIcon className="size-4" />} onChange={preview.show}>
            Preview
          </ToggleAction>
        )}
      </FormActionBar>

      {preview.isOpen && (
        <PreviewPanel preview={preview} title={title} readOnly={readOnly} />
      )}
      {compared === published && (
        <ChangesDialog
          path={`/pages/${id}/revisions/diff?from=published&to=current`}
          version={others.newer?.version ?? data.version}
          title="Not published yet"
          note={`This is what publishing would change on the site.${form.dirty ? " Your unsaved edits are not in it." : ""}`}
          same="The saved draft is the same as the published page."
          onClose={() => setCompared(undefined)}
          extra={
            offersDiscard && (
              <Button variant="danger-soft" onPress={() => setDiscarding(data.version)}>
                Discard draft
              </Button>
            )
          }
        />
      )}
      <ConfirmDialog
        title="Discard the draft?"
        body={
          <>
            The page goes back to the version that visitors see. The draft stays in the history{form.dirty && ", but your unsaved edits do not"}.
            {review?.status === "waiting" && " Nobody has to review it any more."}
            {planned && ` ${noLonger(planned)}`}
          </>
        }
        confirmLabel="Discard draft"
        isOpen={discarding !== undefined}
        onOpenChange={() => setDiscarding(undefined)}
        action={discard}
      />
      {asking === "schedule" && <ScheduleDialog schedule={page.schedule} onClose={closeDialog} onRefusedField={showInForm} action={(at) => act("schedule", "Page scheduled", { at })} />}
      {asking === "submit" && (
        <NoteDialog
          title="Submit for review?"
          text="A reviewer sees the page on the dashboard, and publishes it or sends it back. You can go on editing."
          label="Note for the reviewer (optional)"
          confirmLabel="Submit"
          words={words.current.submit}
          onClose={closeDialog}
          onRefusedField={showInForm}
          action={(note) => act("submit", "Submitted for review", { note })}
        />
      )}
      {asking === "send-back" && (
        <NoteDialog
          title="Send it back?"
          text={`${review?.submitted_by || "The author"} sees your comment on the page and can submit it again.`}
          label="What has to change"
          confirmLabel="Send back"
          required
          words={words.current.sendBack}
          onClose={closeDialog}
          action={(comment) => act("send-back", "Sent back", { comment })}
        />
      )}
      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
