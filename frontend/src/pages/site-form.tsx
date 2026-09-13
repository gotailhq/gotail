import { useEffect, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Card } from "@heroui/react";
import { api, ApiError } from "../api";
import { Field } from "../fields";
import { formPayload, useFormState } from "../formstate";
import type { FieldView } from "../types";
import { ErrorBanner, LinkButton, Loading, PageHeader } from "../ui";
import { useToast } from "../toast";

type Form = { fields: FieldView[] };

export function SiteFormPage({ mode }: { mode: "new" | "edit" }) {
  const { id } = useParams();
  const [data, setData] = useState<Form | null>(null);
  const [error, setError] = useState("");
  const form = useFormState(data?.fields ?? []);
  const nav = useNavigate();
  const toast = useToast();

  useEffect(() => {
    const path = mode === "new" ? "/sites/new" : `/sites/${id}`;
    api.get<Form>(path).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load form"));
  }, [mode, id]);

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!data) return;
    setError("");
    try {
      const payload = formPayload(data.fields, form);
      if (mode === "new") {
        await api.post("/sites", payload);
      } else {
        await api.put(`/sites/${id}`, payload);
      }
      toast("ok", "Site saved");
      nav("/settings/sites");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save site");
    }
  }

  return (
    <div>
      <PageHeader title={mode === "new" ? "Add site" : "Edit site"} />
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
              <Button type="submit">Save site</Button>
              <LinkButton to="/settings/sites">Cancel</LinkButton>
            </Card.Footer>
          </form>
        </Card>
      )}
    </div>
  );
}
