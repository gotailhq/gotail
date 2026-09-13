import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ErrorBanner, LinkButton, Loading, PageHeader } from "../ui";
import { useToast } from "../toast";

type Form = { type_name: string; fields: FieldView[] };

export function SnippetFormPage({ mode }: { mode: "new" | "edit" }) {
  const { table: snippetTable, id } = useParams();
  const [data, setData] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();

  useEffect(() => {
    const path = mode === "new" ? `/snippets/${snippetTable}/new` : `/snippets/${snippetTable}/${id}`;
    api.get<Form>(path).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load form"));
  }, [mode, snippetTable, id]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!data) return;
    setError("");
    try {
      if (mode === "new") {
        await api.post(`/snippets/${snippetTable}`, formPayload(data.fields, form));
      } else {
        await api.put(`/snippets/${snippetTable}/${id}`, formPayload(data.fields, form));
      }
      toast("ok", "Snippet saved");
      nav(`/snippets/${snippetTable}`);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save snippet");
    }
  }

  return (
    <div>
      <PageHeader title={mode === "new" ? `Add ${data?.type_name ?? "snippet"}` : `Edit ${data?.type_name ?? "snippet"}`} />
      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}
      {data && (
        <Card className="max-w-3xl">
          <form onSubmit={submit}>
            <Card.Content className="space-y-4">
              {data.fields.map((f) => (
                <Field key={f.name} field={f} form={form} />
              ))}
            </Card.Content>
            <Card.Footer className="flex gap-2">
              <Button type="submit">Save snippet</Button>
              <LinkButton to={`/snippets/${snippetTable}`}>Cancel</LinkButton>
            </Card.Footer>
          </form>
        </Card>
      )}
    </div>
  );
}
