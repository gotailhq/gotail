import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Button, Card, Input, Label, TextField } from "@heroui/react";
import { api, ApiError } from "../api";
import { ErrorBanner, PageHeader } from "../ui";

export function PageNewPage() {
  const [title, setTitle] = useState("");
  const [slug, setSlug] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const nav = useNavigate();

  async function submit(e: React.FormEvent) {
    e.preventDefault();
    if (!title.trim()) {
      setError("Title is required.");
      return;
    }
    setBusy(true);
    setError("");
    try {
      const d = await api.post<{ id: number }>("/pages", { title, slug });
      nav("/pages/" + d.id, { replace: true });
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Could not create page");
      setBusy(false);
    }
  }

  return (
    <div>
      <PageHeader title="New page" />
      {error && <ErrorBanner>{error}</ErrorBanner>}
      <Card className="max-w-lg">
        <form onSubmit={submit}>
          <Card.Content className="space-y-4">
            <TextField name="title" value={title} onChange={(v) => setTitle(v)} isRequired fullWidth>
              <Label>Title</Label>
              <Input placeholder="Page title" />
            </TextField>
            <TextField name="slug" value={slug} onChange={(v) => setSlug(v)} fullWidth>
              <Label>Slug</Label>
              <Input placeholder="page-slug (optional)" />
            </TextField>
          </Card.Content>
          <Card.Footer className="justify-end">
            <Button type="submit" isPending={busy}>Create page</Button>
          </Card.Footer>
        </form>
      </Card>
    </div>
  );
}
