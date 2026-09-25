import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView, PageRow } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle } from "../ui";
import { useToast } from "../toast";
import { pageIndexPath } from "../blocks/chooserdata";
import { humanizeContentType, joinPath, slugify } from "../format";
import { useDocumentTitle, useSaveShortcut } from "../hooks";

type Form = { fields: FieldView[] };

// Create a page: the parent page, the page type, the title and the slug all
// come from the API form description (`GET /pages/new`), so the screen keeps
// working when a project registers new page types. `?parent=<id>` (used by the
// "Add child page" actions) preselects the parent.
export function PageNewPage() {
  const [params] = useSearchParams();
  const parentParam = params.get("parent") ?? "";
  // The form description is a cached answer keyed by its path (see query.tsx).
  const { data, error: loadError } = useApiQuery<Form>("/pages/new");
  // The parent picker's options are the whole page index, which is its own
  // cached answer: the page screens read the same one.
  const index = useApiQuery<{ rows: PageRow[] }>(pageIndexPath());
  const [error, setError] = useState("");
  const [dismissed, setDismissed] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  // The slug follows the title until the editor edits it themselves.
  const slugEdited = useRef(false);

  useDocumentTitle("New page");

  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the form") : error;
  // A load error the editor dismissed stays dismissed until it changes; a write
  // error is cleared by the next attempt.
  const message = failed === dismissed ? "" : failed;

  // Preselect the parent requested in the URL (e.g. from a section listing).
  useEffect(() => {
    if (!data || !parentParam) return;
    const exists = data.fields.find((f) => f.name === "parent")?.options?.some((o) => o.value === parentParam);
    if (exists) form.setValue("parent", parentParam);
    // form.setValue is stable across renders; only the loaded form matters here.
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
  const parent = useMemo(() => index.data?.rows.find((p) => p.id === parentId), [index.data, parentId]);
  const slug = form.values["slug"] ?? "";
  const publicUrl = parent ? joinPath(parent.url, slug) : undefined;

  useSaveShortcut(save);

  async function save() {
    if (!data || busy) return;
    if (!(form.values["title"] ?? "").trim() || !slug.trim()) {
      setError("Title and slug are required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const created = await api.post<{ id: number }>("/pages", formPayload(data.fields, form));
      toast("ok", "Page created — add content and publish when ready");
      // The new page belongs in the tree and in every listing of it.
      await invalidateApi("/pages");
      nav("/pages/" + created.id, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not create the page");
      setBusy(false);
    }
  }

  const backTo = parentParam ? `/pages?section=${parentParam}` : "/pages";

  return (
    <div>
      <PageHeader
        title="New page"
        description={parent ? `Under “${parent.title}”` : undefined}
        crumbs={[{ label: "Pages", url: "/pages" }, { label: "New page" }]}
      />

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}
      
      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>Page details</SectionTitle>
          </Card.Header>
          <form
            id="page-new-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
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
          </form>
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
