import { useCallback, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { api } from "../api";
import { PERM, useCan } from "../auth";
import { ScopedForm } from "../action-buttons";
import type { FormScope } from "../actions";
import { Field } from "../fields";
import { joinPath, slugify } from "../format";
import { useFieldValue, useFormState } from "../formstate";
import { backTo } from "../list-address";
import { useDocumentTitle, useFailure, useIsOpen } from "../hooks";
import { useSaveShortcut, useUnsavedChanges } from "../unsaved";
import { invalidateApi, useApiQuery } from "../query";
import { toast } from "../toast";
import type { Crumb, FieldView } from "../types";
import { ButtonLink } from "../buttons";
import { FormActionBar, FormSkeleton } from "../form-layout";
import { LoadFailure, MutedText, PageHeader, SectionTitle } from "../ui";
import { UnsavedChangesDialog } from "../confirm";

type Form = { fields: FieldView[]; crumbs: Crumb[]; parent_url: string };

// ?parent=<id> says where the page goes. Without it the server suggests a place.
export function PageNewPage() {
  const [parent, setParent] = useState(useSearchParams()[0].get("parent"));
  const { data, error, refetch, isPlaceholderData } = useApiQuery<Form>(`/pages/new${parent === null ? "" : `?parent=${parent}`}`, {
    placeholderData: keepPreviousData,
  });
  const can = useCan();
  const failure = useFailure(null, "");
  const form = useFormState(data?.fields ?? []);
  const [busy, setBusy] = useState(false);
  const nav = useNavigate();
  const guard = useUnsavedChanges(() => form.dirty);
  const isOpen = useIsOpen();
  // The slug follows the title until the editor edits it themselves.
  const slugEdited = useRef(false);
  useDocumentTitle("New page");

  const onValueChange = useCallback(
    (name: string, value: string) => {
      if (name === "title" && !slugEdited.current) form.setValue("slug", slugify(value));
      if (name === "slug") slugEdited.current = true;
      if (name === "parent") setParent(value);
    },
    [form]
  );

  const types = data?.fields.find((f) => f.name === "content_type")?.options ?? [];
  const ready = !!data && !isPlaceholderData && types.length > 0;
  const slug = useFieldValue(form, "slug") ?? "";
  const crumbs = data?.crumbs ?? [{ label: "Pages", url: "/pages" }];

  useSaveShortcut(save, busy, () => form.dirty);

  async function save() {
    if (!ready || busy) return;
    if (!(form.values["title"] ?? "").trim() || !slug.trim()) {
      failure.show("Title and slug are required.");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      const created = await form.submit((body) => api.post<{ id: number }>("/pages", body));
      toast("ok", "Page created");
      await invalidateApi("/pages");
      guard.allow();
      if (isOpen.current) nav("/pages/" + created.id, { replace: true });
    } catch (err) {
      failure.show(err, "Could not create the page");
      setBusy(false);
    }
  }

  const scope: FormScope = { resource: "pages", form, read: () => ({ targets: [{ id: "new", label: form.values["title"] || "New page", type: form.values["content_type"] }], data: { ...form.values } }), save };
  const back = backTo(crumbs[crumbs.length - 1].url ?? "/pages");

  return (
    <div>
      <PageHeader title="New page" crumbs={[...crumbs, { label: "New page" }]} />

      {!data ? (
        error ? <LoadFailure error={error} noun="parent page" back="/pages" retry={refetch} /> : <FormSkeleton />
      ) : (
        <>
          <Card className="max-w-3xl">
            <Card.Header>
              <SectionTitle>Page details</SectionTitle>
            </Card.Header>
            <ScopedForm id="page-new-form" scope={scope} locked={busy}>
              <Card.Content className="space-y-5">
                {data.fields
                  .filter((f) => types.length > 0 || f.name === "parent")
                  .map((f) => (
                    <Field
                      key={f.name}
                      field={f}
                      form={form}
                      onValueChange={onValueChange}
                      hint={
                        f.name === "slug" && data.parent_url && slug ? (
                          <MutedText className="mt-1.5 block">
                            Address: <code className="font-mono">{joinPath(data.parent_url, slug)}</code>
                          </MutedText>
                        ) : undefined
                      }
                    />
                  ))}
                <MutedText>
                  {types.length > 0
                    ? `The page starts as a draft. You add its content on the next screen, and ${can(PERM.pagePublish) ? "publish it" : "submit it for a review"} when it is ready.`
                    : "No page goes below this one. Choose another parent page."}
                </MutedText>
              </Card.Content>
            </ScopedForm>
          </Card>

          <FormActionBar failure={failure} hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
            <Button type="submit" form="page-new-form" isPending={busy} isDisabled={!ready}>
              Create page
            </Button>
            <ButtonLink to={back} variant="outline">
              Cancel
            </ButtonLink>
          </FormActionBar>
        </>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
