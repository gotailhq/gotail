import { useCallback, useEffect, useMemo, useState } from "react";
import { Button, Card, Input, Label, Table, TextField } from "@heroui/react";
import { api, ApiError, uploadMedia } from "../api";
import type { MediaImage } from "../types";
import { ConfirmAction, EmptyState, ErrorBanner, IconAction, MutedText, PageHeader, SectionTitle, TableSurface } from "../ui";
import { ExternalLinkIcon, ImageIcon, SearchIcon, TrashIcon, UploadIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";
import { fileSize } from "../format";

type ListData = { images: MediaImage[] };

export function MediaListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [query, setQuery] = useState("");
  const toast = useToast();
  useDocumentTitle("Images");

  const load = useCallback(() => {
    api
      .get<ListData>("/media")
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load images"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const pickFile = (f: File | null) => {
    setFile(f);
    // Prefill the title from the file name, unless the editor typed one.
    if (f && !title.trim()) setTitle(f.name.replace(/\.[^.]+$/, ""));
  };

  async function upload(e: React.FormEvent) {
    e.preventDefault();
    if (!file) {
      // Kept enabled rather than disabled (a faded solid button reads as broken);
      // the missing piece is named instead.
      toast("err", "Choose a file to upload first");
      return;
    }
    setBusy(true);
    setError("");
    try {
      await uploadMedia(file, title, altText);
      toast("ok", `“${title || file.name}” uploaded`);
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

  const images = data?.images ?? [];
  const shown = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return images;
    return images.filter((i) => i.title.toLowerCase().includes(q) || (i.alt_text ?? "").toLowerCase().includes(q));
  }, [images, query]);

  const missingAlt = images.filter((i) => !i.alt_text).length;

  return (
    <div>
      <PageHeader
        title="Images"
        description={
          images.length > 0
            ? `${images.length} image${images.length === 1 ? "" : "s"} in the library${missingAlt > 0 ? ` · ${missingAlt} without alt text` : ""}.`
            : "Upload images once and reuse them in pages and blocks."
        }
      />

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      
      {data && (
        <>
          <Card className="mb-6">
            <Card.Header>
              <SectionTitle>Upload an image</SectionTitle>
            </Card.Header>
            <Card.Content>
              <form onSubmit={upload} className="space-y-4">
                <div
                  onDragOver={(e) => {
                    e.preventDefault();
                    setDragging(true);
                  }}
                  onDragLeave={() => setDragging(false)}
                  onDrop={(e) => {
                    e.preventDefault();
                    setDragging(false);
                    pickFile(e.dataTransfer.files?.[0] ?? null);
                  }}
                  className={`flex flex-col items-center justify-center gap-2 rounded-xl border border-dashed px-6 py-8 text-center transition-colors ${
                    dragging ? "border-accent bg-accent-soft" : "border-border bg-surface-secondary"
                  }`}
                >
                  <span className="grid size-10 place-items-center rounded-full bg-surface text-muted">
                    <UploadIcon className="size-5" />
                  </span>
                  <p className="text-sm">
                    {file ? (
                      <>
                        <span className="font-medium">{file.name}</span>{" "}
                        <span className="text-muted">({fileSize(file.size)})</span>
                      </>
                    ) : (
                      "Drag an image here, or choose a file"
                    )}
                  </p>
                  <label htmlFor="media-file" className="cursor-pointer text-sm font-medium text-accent hover:underline">
                    {file ? "Choose a different file" : "Browse files"}
                  </label>
                  <input
                    id="media-file"
                    type="file"
                    accept="image/*"
                    className="sr-only"
                    onChange={(e) => pickFile(e.target.files?.[0] ?? null)}
                  />
                  <MutedText>PNG, JPEG, GIF, WebP or SVG.</MutedText>
                </div>

                <div className="flex flex-wrap items-end gap-3">
                  <TextField className="min-w-56 flex-1" value={title} onChange={setTitle}>
                    <Label>Title</Label>
                    <Input placeholder="How the image is listed in the library" />
                  </TextField>
                  <TextField className="min-w-56 flex-1" value={altText} onChange={setAltText}>
                    <Label>Alt text</Label>
                    <Input placeholder="Describe the image for screen readers" />
                  </TextField>
                  <Button type="submit" variant="primary" isPending={busy}>
                    Upload
                  </Button>
                </div>
              </form>
            </Card.Content>
          </Card>

          {images.length === 0 ? (
            <EmptyState
              icon={<ImageIcon className="size-5" />}
              title="No images yet"
              description="Uploaded images can be picked in StreamField blocks, image fields and SEO settings."
            />
          ) : (
            <>
              <div className="mb-3 flex flex-wrap items-center gap-3">
                <TextField className="w-72 max-w-full" value={query} onChange={setQuery}>
                  <Label className="sr-only">Filter images</Label>
                  <Input placeholder="Filter by title or alt text" />
                </TextField>
                <MutedText>
                  <span className="inline-flex items-center gap-1.5">
                    <SearchIcon className="size-3.5" />
                    {shown.length} of {images.length} shown
                  </span>
                </MutedText>
              </div>

              <TableSurface>
                <Table variant="secondary">
                  <Table.ScrollContainer>
                    <Table.Content aria-label="Images">
                      <Table.Header>
                        <Table.Column style={{ minWidth: "72px" }}>Preview</Table.Column>
                        <Table.Column isRowHeader style={{ minWidth: "160px" }}>Title</Table.Column>
                        <Table.Column style={{ minWidth: "240px" }}>Alt text</Table.Column>
                        <Table.Column>Dimensions</Table.Column>
                        <Table.Column>Size</Table.Column>
                        <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                      </Table.Header>
                      <Table.Body>
                        {shown.length === 0 && (
                          <Table.Row>
                            <Table.Cell colSpan={6} className="text-muted">
                              No image matches “{query}”.
                            </Table.Cell>
                          </Table.Row>
                        )}
                        {shown.map((img) => (
                          <Table.Row key={img.id}>
                            <Table.Cell>
                              <img
                                src={img.file_url}
                                alt=""
                                loading="lazy"
                                className="size-10 rounded border border-border bg-surface-secondary object-cover"
                              />
                            </Table.Cell>
                            <Table.Cell className="font-medium">{img.title}</Table.Cell>
                            <Table.Cell>
                              <input
                                defaultValue={img.alt_text ?? ""}
                                aria-label={`Alt text for ${img.title}`}
                                onBlur={(e) => {
                                  const v = e.target.value;
                                  if (v !== (img.alt_text ?? "")) void saveAlt(img.id, v);
                                }}
                                placeholder="Add alt text"
                                className={`w-full min-w-40 rounded-md border bg-field px-2 py-1 text-sm text-foreground outline-none placeholder:text-field-placeholder focus:ring-2 focus:ring-focus ${
                                  img.alt_text ? "border-border" : "border-warning"
                                }`}
                              />
                            </Table.Cell>
                            <Table.Cell className="text-muted">
                              {img.width}×{img.height}
                            </Table.Cell>
                            <Table.Cell className="text-muted">{img.size_kb}</Table.Cell>
                            <Table.Cell style={{ textAlign: "right" }}>
                              <div className="flex items-center justify-end gap-2">
                                <IconAction label={`Open ${img.title} in a new tab`} icon={<ExternalLinkIcon className="size-4" />} href={img.file_url} />
                                <ConfirmAction
                                  title="Delete image"
                                  body={
                                    <>
                                      <strong>{img.title}</strong> will be removed from the library. Pages and blocks that reference it
                                      will lose the image.
                                    </>
                                  }
                                  label="Delete"
                                  icon={<TrashIcon className="size-4" />}
                                  action={() => del(img.id)}
                                />
                              </div>
                            </Table.Cell>
                          </Table.Row>
                        ))}
                      </Table.Body>
                    </Table.Content>
                  </Table.ScrollContainer>
                </Table>
              </TableSurface>

              <MutedText className="mt-3">Alt text saves when you leave the field. Images without alt text are outlined in amber.</MutedText>
            </>
          )}
        </>
      )}
    </div>
  );
}
