import { useCallback, useEffect, useState } from "react";
import { Button, Card, Input, Label, Table, TextField } from "@heroui/react";
import { api, ApiError, uploadMedia } from "../api";
import type { MediaImage } from "../types";
import { ConfirmAction, ErrorBanner, Loading, MutedText, PageHeader, SectionTitle, TableSurface } from "../ui";
import { useToast } from "../toast";

type ListData = { images: MediaImage[] };

export function MediaListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>("/media").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load images"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  async function upload(e: React.FormEvent) {
    e.preventDefault();
    if (!file) return;
    setBusy(true);
    try {
      await uploadMedia(file, title, altText);
      toast("ok", "Image uploaded");
      setFile(null);
      setTitle("");
      setAltText("");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  async function saveAlt(id: number, alt: string) {
    try {
      await api.put(`/media/${id}`, { alt_text: alt });
      toast("ok", "Alt text saved");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save alt text");
    }
  }

  async function del(id: number) {
    try {
      await api.del(`/media/${id}`);
      toast("ok", "Image deleted");
      load();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Delete failed");
    }
  }

  return (
    <div>
      <PageHeader title="Images" />

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}

      {data && (
        <>
          <Card className="mb-6">
            <Card.Header>
              <SectionTitle>Upload image</SectionTitle>
            </Card.Header>
            <Card.Content>
              <form onSubmit={upload} className="flex flex-wrap items-end gap-3">
                <div className="flex flex-col gap-1">
                  <label className="text-sm text-muted" htmlFor="media-file">
                    File
                  </label>
                  <input id="media-file" type="file" accept="image/*" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
                </div>
                <TextField className="w-64" value={title} onChange={setTitle}>
                  <Label>Title</Label>
                  <Input placeholder="Image title" />
                </TextField>
                <TextField className="w-64" value={altText} onChange={setAltText}>
                  <Label>Alt text</Label>
                  <Input placeholder="Description for accessibility" />
                </TextField>
                <Button type="submit" size="sm" variant="primary" isPending={busy}>
                  Upload
                </Button>
              </form>
            </Card.Content>
          </Card>

          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Images">
                  <Table.Header>
                    <Table.Column style={{ minWidth: "72px" }}>Preview</Table.Column>
                    <Table.Column style={{ minWidth: "140px" }}>Title</Table.Column>
                    <Table.Column style={{ minWidth: "240px" }}>Alt text</Table.Column>
                    <Table.Column>Dimensions</Table.Column>
                    <Table.Column>Size</Table.Column>
                    <Table.Column>Type</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.images.length === 0 && (
                      <Table.Row>
                        <Table.Cell colSpan={7} className="text-muted">
                          No images yet. Upload one above.
                        </Table.Cell>
                      </Table.Row>
                    )}
                    {data.images.map((img) => (
                      <Table.Row key={img.id}>
                        <Table.Cell>
                          <img src={img.file_url} alt="" className="h-10 w-10 rounded object-cover" />
                        </Table.Cell>
                        <Table.Cell className="font-medium">{img.title}</Table.Cell>
                        <Table.Cell>
                          <input
                            defaultValue={img.alt_text ?? ""}
                            onBlur={(e) => {
                              const v = e.target.value;
                              if (v !== (img.alt_text ?? "")) void saveAlt(img.id, v);
                            }}
                            placeholder="Add alt text"
                            className="w-full min-w-40 rounded-md border border-[var(--border)] bg-[var(--surface)] px-2 py-1 text-sm outline-none focus:border-[var(--accent)]"
                          />
                        </Table.Cell>
                        <Table.Cell className="text-muted">
                          {img.width}×{img.height}
                        </Table.Cell>
                        <Table.Cell className="text-muted">{img.size_kb}</Table.Cell>
                        <Table.Cell className="text-muted">{img.mime}</Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <ConfirmAction title="Delete image" body={`Delete "${img.title}"?`} label="Delete" action={() => del(img.id)} />
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          {data.images.length > 0 && (
            <MutedText className="mt-3">
              {data.images.length} image{data.images.length === 1 ? "" : "s"}. Alt text saves on blur.
            </MutedText>
          )}
        </>
      )}
    </div>
  );
}
