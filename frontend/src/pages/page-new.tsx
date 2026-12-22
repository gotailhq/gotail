import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { useFormState } from "../formstate";
import type { FieldView, PageRow } from "../types";
import { ActionButton, FailureBanner, FormActionBar, MutedText, PageHeader, SectionTitle } from "../ui";
import { ScopedForm } from "../extension-actions";
import type { FormScope } from "../extensions";
import { useToast } from "../toast";
import { pageItemPath } from "../blocks/chooserdata";
import { humanizeContentType, joinPath, slugify } from "../format";
import { useDocumentTitle, useSaveShortcut, useFailure } from "../hooks";

type Form = { fields: FieldView[] };

// ?parent=<id> preselects the parent page.
export function PageNewPage() {
  const [params] = useSearchParams();
  const parentParam = params.get("parent") ?? "";
  const { data, error: loadError } = useApiQuery<Form>("/pages/new");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  // The slug follows the title until the editor edits it themselves.
  const slugEdited = useRef(false);

  useDocumentTitle("New page");

  const failure = useFailure(loadError, "Failed to load the form");

  useEffect(() => {
    if (!data || !parentParam) return;
    form.setValue("parent", parentParam);
    // form is a new object on every render, so it is not a dependency.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, parentParam]);

  const onValueChange = useCallback(
    (name: string, value: string) => {
      if (name === "title" && !slugEdited.current) form.setValue("slug", slugify(value));
      if (name === "slug") slugEdited.current = true;
    },
    [form]
  );

  const parentId = Number(form.values["parent"] ?? "0");
  const { data: parentPage } = useApiQuery<{ rows: PageRow[] }>(pageItemPath(parentId), { enabled: parentId > 0 });
  const parentUrl = parentPage?.rows[0]?.url;
  const slug = form.values["slug"] ?? "";
  const publicUrl = parentUrl !== undefined && slug ? joinPath(parentUrl, slug) : undefined;

  useSaveShortcut(save);

  async function save() {
    if (!data || busy) return;
    if (!(form.values["title"] ?? "").trim() || !slug.trim()) {
      failure.show("Title and slug are required.");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      const created = await form.submit((body) => api.post<{ id: number }>("/pages", body));
      toast("ok", "Page created — add content and publish when ready");
      await invalidateApi("/pages");
      nav("/pages/" + created.id, { replace: true });
    } catch (err) {
      failure.show(err, "Could not create the page");
      setBusy(false);
    }
  }

  const backTo = parentParam ? `/pages?section=${parentParam}` : "/pages";

  const scope: FormScope = { resource: "pages", targets: [{ id: "new", label: form.values["title"] || "New page", type: form.values["content_type"] }], data: form.data, save };

  return (
    <div>
      <PageHeader
        title="New page"
        description={parentPage?.rows[0]?.title ? `Under “${parentPage.rows[0].title}”` : undefined}
        crumbs={[{ label: "Pages", url: "/pages" }, { label: "New page" }]}
      />

      <FailureBanner failure={failure} />
      
      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Page details</SectionTitle>
          </Card.Header>
          <ScopedForm id="page-new-form" scope={scope} locked={busy}>
            <Card.Content className="space-y-5">
              {data.fields.map((f) => (
                <Field
                  key={f.name}
                  field={f}
                  form={form}
                  onValueChange={onValueChange}
                  optionLabel={f.name === "content_type" ? (o) => humanizeContentType(o.value) : undefined}
                  hint={
                    f.name === "slug" && publicUrl !== undefined ? (
                      <MutedText className="mt-1.5 block">
                        Public URL: <code className="font-mono">{publicUrl}</code>
                      </MutedText>
                    ) : undefined
                  }
                />
              ))}
              <MutedText>
                The page is created as a draft. You can add content on the next screen and publish it when it is ready.
              </MutedText>
            </Card.Content>
          </ScopedForm>
        </Card>
      )}

      {data && (
        <FormActionBar hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
          <Button type="submit" form="page-new-form" isPending={busy}>
            Create page
          </Button>
          <ActionButton to={backTo} variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}
    </div>
  );
}
