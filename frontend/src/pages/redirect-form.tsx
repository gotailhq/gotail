import { useEffect, useState } from "react";
import { useNavigate, useParams, useSearchParams } from "react-router-dom";
import { Button, Card, Chip, Description, Label } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ActionButton, ErrorBanner, FormActionBar, MutedText, PageHeader, SectionTitle, UnsavedChangesDialog } from "../ui";
import { LinkIcon } from "../icons";
import { PageChooser } from "../blocks/choosers";
import { useToast } from "../toast";
import { useDocumentTitle, useSaveShortcut, useUnsavedChanges } from "../hooks";
import type { RedirectRow } from "./redirects";

type Form = {
  fields: FieldView[];
  // Only the edit screen gets the redirect itself: its path and its site are
  // facts about the row, not fields — a redirect that answers for a different
  // path is a different redirect.
  redirect?: RedirectRow;
};

export function RedirectFormPage({ mode }: { mode: "new" | "edit" }) {
  const { id } = useParams();
  const [params] = useSearchParams();
  // A caller that knows which URL just stopped working can link here with it in
  // the query string; the API turns it into the form's pre-filled old path.
  const pathParam = params.get("path") ?? "";
  const [data, setData] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();
  const guard = useUnsavedChanges(form.dirty);

  useSaveShortcut(save);

  useDocumentTitle(mode === "new" ? "Add redirect" : "Edit redirect");

  useEffect(() => {
    // Clear the previous record before loading another one (history
    // back/forward between two redirects): a stale form must never be editable.
    setData(null);
    setError("");
    const query = mode === "new" && pathParam ? `?path=${encodeURIComponent(pathParam)}` : "";
    const path = mode === "new" ? `/redirects/new${query}` : `/redirects/${id}`;
    api
      .get<Form>(path)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load the form"));
  }, [mode, id, pathParam]);

  async function save() {
    if (!data || busy) return;
    setBusy(true);
    setError("");
    try {
      // In edit mode these are the destination fields alone (page, url,
      // permanent): the path and the site were fixed when the redirect was
      // created and the API does not accept changes to them.
      const payload = formPayload(data.fields, form);
      if (mode === "new") {
        await api.post("/redirects", payload);
      } else {
        await api.put(`/redirects/${id}`, payload);
      }
      toast("ok", mode === "new" ? "Redirect added" : "Redirect saved");
      form.reset();
      guard.allow();
      nav("/settings/redirects");
    } catch (err) {
      // A path that is already taken — by another redirect or by a live page —
      // comes back as a 409 whose message says so.
      setError(err instanceof ApiError ? err.message : "Failed to save the redirect");
      setBusy(false);
    }
  }

  const redirect = data?.redirect;

  return (
    <div>
      <PageHeader
        title={mode === "new" ? "Add redirect" : "Edit redirect"}
        crumbs={[
          { label: "Redirects", url: "/settings/redirects" },
          { label: mode === "new" ? "New redirect" : "Edit redirect" },
        ]}
      >
        {form.dirty && <Chip color="accent" variant="soft">Unsaved edits</Chip>}
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}

      {redirect && (
        <div className="mb-5 max-w-3xl">
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className="text-muted">Answers for</span>
            <span className="font-mono font-medium">{redirect.old_path}</span>
            <span className="text-muted">on</span>
            {redirect.hostname ? (
              <span className="font-medium">{redirect.hostname}</span>
            ) : (
              <span className="text-muted">a site that no longer exists</span>
            )}
          </div>
          <MutedText className="mt-1 block">
            The path and the site cannot be changed here — delete this redirect and add another to move it.
          </MutedText>
          {redirect.broken && (
            // Why someone opens this screen: the stored destination no longer
            // serves anybody, and choosing a new one is the fix.
            <p className="mt-1 text-xs text-danger">
              The destination page is unpublished or no longer exists, so this redirect serves nobody — choose a new
              destination to fix it.
            </p>
          )}
        </div>
      )}

      {data && (
        <Card className="max-w-3xl">
          <Card.Header>
            <SectionTitle>
              <span className="flex items-center gap-2">
                <LinkIcon className="size-4 text-muted" />
                Redirect
              </span>
            </SectionTitle>
          </Card.Header>
          <form
            id="redirect-form"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            <Card.Content className="space-y-5">
              {data.fields.map((f) =>
                // The page destination is the admin's own page chooser, not a
                // generic control: it searches and pages through the tree, which
                // a select of every page cannot do. The chosen id goes back into
                // the form state, so the payload is built the same way for every
                // field.
                f.name === "page" ? (
                  <div key={f.name}>
                    <Label>{f.label}</Label>
                    <PageChooser
                      value={Number(form.values["page"]) || 0}
                      onChange={(pageId) => form.setValue("page", pageId ? String(pageId) : "")}
                    />
                    {f.help_text && <Description>{f.help_text}</Description>}
                  </div>
                ) : (
                  <Field key={f.name} field={f} form={form} />
                )
              )}
              <MutedText>
                A page destination keeps working when the page moves again; a URL destination is for everything else, including
                paths that were never a page here.
              </MutedText>
            </Card.Content>
          </form>
        </Card>
      )}

      {data && (
        <FormActionBar hint={form.dirty ? "Unsaved edits — Ctrl/⌘+S saves." : "Ctrl/⌘+S saves."}>
          <Button type="submit" form="redirect-form" isPending={busy}>
            {mode === "new" ? "Create redirect" : "Save redirect"}
          </Button>
          <ActionButton to="/settings/redirects" variant="outline">
            Cancel
          </ActionButton>
        </FormActionBar>
      )}

      <UnsavedChangesDialog guard={guard} />
    </div>
  );
}
