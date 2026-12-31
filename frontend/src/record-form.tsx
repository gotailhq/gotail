// What the screens with the form of one record share.
import { useState, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api } from "./api";
import { FormActions, ScopedForm } from "./action-buttons";
import type { ActionResource, FormScope } from "./actions";
import { Field, fieldSections, refuseEmpty } from "./fields";
import { FOCAL_POINT } from "./focal-point";
import { backTo, withWayBack } from "./list-address";
import { useDocumentTitle, useFailure, useIsOpen } from "./hooks";
import { useSaveShortcut, useStillMay, useUnsavedChanges } from "./unsaved";
import { OthersNotice, useShared } from "./parallel";
import { afterSave, forgetApi, invalidateApi } from "./query";
import { toast } from "./toast";
import { questionOf, toastDeleted, type Trashed } from "./trash";
import type { Crumb, FieldView } from "./types";
import { ButtonLink } from "./buttons";
import { ConfirmAction, UnsavedChangesDialog, type Question } from "./confirm";
import { FormActionBar, FormSection, FormSkeleton, ImagesNotice } from "./form-layout";
import { LoadFailure, MutedText, PageHeader, SectionTitle } from "./ui";

type Body = Record<string, string>;

export const SEE_ONLY = "Your group can see this, but not change it.";

export function useRecordForm<D extends { fields: FieldView[] }, A = unknown>({
  base,
  id,
  query = "",
  noun,
  perm,
  whyReadOnly,
  isEdited,
  needs = [],
  editsOnly,
  body = (sent) => sent,
  saved,
  invalidates,
  next,
  moves = () => !id,
}: {
  base: string;
  id?: string;
  query?: string;
  noun: string;
  perm?: string;
  whyReadOnly?: (data: D) => string;
  isEdited?: (data: D) => boolean;
  needs?: string[]; // fields that must not be empty
  // The server keeps what it is not sent. So nobody undoes what somebody else has saved meanwhile.
  editsOnly?: boolean;
  body?: (sent: Body, data: D, typed: Body) => unknown;
  saved: (answer: A, typed: Body) => string;
  invalidates: string[];
  // The address of the saved record, for a new one and for one that got another name.
  next?: (answer: A) => string;
  // Whether a save will go there: the form is locked, as it opens anew.
  moves?: (typed: Body) => boolean;
}) {
  const path = id ? `${base}/${id}` : `${base}/new${query}`;
  const mayEdit = useStillMay(perm);
  const lock = (d?: D) => (!id || !d ? "" : !mayEdit ? SEE_ONLY : (whyReadOnly?.(d) ?? ""));
  const { data, error, refetch, form, submit, others } = useShared<D>(path, noun, (d) => ({ readOnly: lock(d) !== "" }));
  const readOnly = lock(data);
  const failure = useFailure(null, "");
  const nav = useNavigate();
  const loc = useLocation();
  const [busy, setBusy] = useState(false);
  const [locked, setLocked] = useState(false);
  const isOpen = useIsOpen();
  const otherEdits = !!data && !!isEdited?.(data);
  const hasEdits = () => form.dirty || otherEdits;
  const guard = useUnsavedChanges(hasEdits, form.leave);

  async function save() {
    if (!data || busy || readOnly) return;
    if (id && !hasEdits()) {
      toast("ok", "No changes to save");
      return;
    }
    const typed = form.values;
    // The server still has to refuse a required field that is empty.
    const isSent = ([name, value]: [string, string]) => value !== form.saved[name] || (!value && data.fields.some((f) => f.name === name && f.required));
    setBusy(true);
    setLocked(moves(typed));
    failure.clear();
    try {
      refuseEmpty(data.fields, typed, needs);
      const answer = await submit((all, version) => {
        const sent = body(editsOnly && id ? Object.fromEntries(Object.entries(all).filter(isSent)) : all, data, all);
        return id ? api.put<A>(path + version, sent) : api.post<A>(base, sent);
      });
      toast("ok", saved(answer, typed));
      await afterSave(path, ...invalidates);
      const to = next?.(answer);
      if (to && to !== loc.pathname && isOpen.current) {
        guard.allow();
        nav(to, { replace: true });
        return; // still busy, or one more Ctrl+S would create another record before the next screen is there
      }
    } catch (err) {
      failure.show(err, `Failed to save the ${noun}`);
    }
    setBusy(false);
    setLocked(false);
  }
  useSaveShortcut(save, busy, hasEdits);

  async function remove() {
    const gone = await api.del<Trashed>(path);
    toastDeleted(`The ${noun} was deleted`, [gone], ...invalidates);
    guard.allow();
    forgetApi(path);
    void invalidateApi(...invalidates);
  }

  return { id, noun, data, error, refetch, failure, form, busy, locked, dirty: hasEdits(), readOnly, guard, others, save, remove };
}

type Props = {
  record: Omit<ReturnType<typeof useRecordForm>, "data"> & { data?: { fields: FieldView[] } };
  title: string;
  description?: ReactNode;
  crumbs: Crumb[];
  chips?: ReactNode;
  // label is read when an action needs it. data is what the form does not have itself.
  target: { resource: ActionResource; label: () => string; type?: string; data?: Record<string, unknown> };
  back: string;
  heading: ReactNode;
  saveLabel?: string;
  intro?: ReactNode;
  aside?: ReactNode;
  note?: ReactNode;
  children?: ReactNode;
  links?: ReactNode;
  deletionWarning?: Question;
  onValueChange?: (name: string, value: string) => void;
};

export function RecordScreen({
  record, title, description, crumbs, chips, target, back, heading, saveLabel = record.id ? "Save" : `Create ${record.noun}`, intro, aside, note, children, links, deletionWarning, onValueChange,
}: Props) {
  const { id, data, error, failure, form, busy, dirty, readOnly, guard } = record;
  const nav = useNavigate();
  useDocumentTitle(title);

  const sections = fieldSections((data?.fields ?? []).filter((f) => f.kind !== FOCAL_POINT)); // that is on the picture
  const scope: FormScope = {
    resource: target.resource,
    form,
    read: () => ({ targets: [{ id: id || "new", label: target.label(), type: target.type }], data: { ...form.values, ...target.data } }),
    save: readOnly ? undefined : record.save,
  };

  const card = (
    <Card className={aside ? "" : "max-w-3xl"}>
      {!sections.some((s) => s.title) && (
        <Card.Header>
          <SectionTitle>{heading}</SectionTitle>
        </Card.Header>
      )}
      <ScopedForm id="record-form" scope={scope}>
        <Card.Content>
          {readOnly && <MutedText className="mb-5 block">{readOnly}</MutedText>}
          {sections.map((s, i) => (
            <FormSection key={i} title={s.title}>
              {s.fields.map((f) => (
                <Field key={f.name} field={f} form={form} onValueChange={onValueChange} refusal={failure.of(f.name)} />
              ))}
            </FormSection>
          ))}
          {note && <div className="mt-5 space-y-5">{note}</div>}
        </Card.Content>
      </ScopedForm>
    </Card>
  );

  return (
    <div>
      <PageHeader title={title} description={description} crumbs={withWayBack(crumbs)} unsaved={dirty}>
        {chips}
      </PageHeader>

      {!data ? (
        error ? <LoadFailure error={error} noun={record.noun} back={back} retry={record.refetch} /> : <FormSkeleton />
      ) : (
        <>
          <div inert={record.locked}>
            {intro}
            {aside ? (
              // Beside the form, as with pages. On a phone it comes first.
              <div className="grid grid-cols-1 items-start gap-6 lg:grid-cols-[minmax(0,1fr)_18rem] xl:grid-cols-[minmax(0,48rem)_minmax(22rem,1fr)]">
                <div>
                  {card}
                  {children}
                </div>
                <div className="max-lg:order-first lg:sticky lg:top-6">{aside}</div>
              </div>
            ) : (
              <>
                {card}
                {children}
              </>
            )}
          </div>

          <FormActionBar
            failure={failure}
            notice={
              <>
                <OthersNotice others={record.others} />
                <ImagesNotice form={form} />
              </>
            }
            hint={readOnly ? undefined : dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}
            secondary={
              <>
                <FormActions {...scope} />
                {links}
              </>
            }
            destructive={
              id && deletionWarning ? (
                <ConfirmAction
                  title={questionOf(title)}
                  body={deletionWarning}
                  confirmLabel={`Delete ${record.noun}`}
                  action={async () => {
                    await record.remove();
                    nav(backTo(back));
                  }}
                />
              ) : undefined
            }
          >
            {!readOnly && (
              <Button type="submit" form="record-form" isPending={busy}>
                {saveLabel}
              </Button>
            )}
            {!id && (
              <ButtonLink to={backTo(back)} variant="outline">
                Cancel
              </ButtonLink>
            )}
          </FormActionBar>
        </>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
