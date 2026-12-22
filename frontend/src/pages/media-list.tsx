import { useState } from "react";
import { Button, Card, Input, Label, Table, TextField } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import { Allowed, PERM, useCan } from "../auth";
import { api, uploadMedia } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import type { MediaImage } from "../types";
import { thumbURL } from "../types";
import { ConfirmAction, EmptyState, FailureBanner, IconAction, MutedText, PageHeader, Pager, SearchInput, SectionTitle, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { ExternalLinkIcon, ImageIcon, PencilIcon, TrashIcon, UploadIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useFailure, useListSearch } from "../hooks";
import { fileSize, titleFromFile } from "../format";
import { CHOOSER_PER_PAGE, listParams } from "../blocks/chooserdata";

type ListData = { images: MediaImage[]; total: number };

export function MediaListPage() {
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [altText, setAltText] = useState("");
  const [busy, setBusy] = useState(false);
  const [dragging, setDragging] = useState(false);
  const { query, setQuery, q, page, setPage } = useListSearch();
  const toast = useToast();
  const canEdit = useCan()(PERM.mediaEdit);
  const nav = useNavigate();
  useDocumentTitle("Images");

  const { data, error: loadError } = useApiQuery<ListData>(`/media?${listParams(q, page)}`, { placeholderData: keepPreviousData });
  const failure = useFailure(loadError, "Failed to load images");

  const pickFile = (f: File | null) => {
    setFile(f);
    setTitle(titleFromFile(title, f, file));
  };

  async function upload(e: React.FormEvent) {
    e.preventDefault();
    if (!file) {
      // The button stays enabled, because HeroUI's disabled style is hard to read.
      toast("err", "Choose a file to upload first");
      return;
    }
    setBusy(true);
    failure.clear();
    try {
      await uploadMedia(file, title, altText);
      toast("ok", `“${title || file.name}” uploaded`);
      setFile(null);
      setTitle("");
      setAltText("");
      await invalidateApi("/media");
    } catch (err) {
      failure.show(err, "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  async function saveAlt(id: number, alt: string) {
    try {
      await api.put(`/media/${id}`, { alt_text: alt });
      toast("ok", "Alt text saved");
      await invalidateApi("/media");
    } catch (err) {
      failure.show(err, "Failed to save alt text");
    }
  }

  async function del(id: number) {
    try {
      await api.del(`/media/${id}`);
      toast("ok", "Image deleted");
      await invalidateApi("/media");
    } catch (err) {
      failure.show(err, "Delete failed");
    }
  }

  const images = data?.images ?? [];
  const total = data?.total ?? 0;

  return (
    <div>
      <PageHeader
        title="Images"
        description={
          total > 0
            ? `${total} image${total === 1 ? "" : "s"} in the library.`
            : "Upload images once and reuse them in pages and blocks."
        }
      />

      <FailureBanner failure={failure} />
      
      {data && (
        <>
          <Allowed perm={PERM.mediaUpload}>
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
          </Allowed>

          {total === 0 && !q ? (
            <EmptyState
              icon={<ImageIcon className="size-5" />}
              title="No images yet"
              description="Uploaded images can be picked in StreamField blocks, image fields and SEO settings."
            />
          ) : (
            <>
              <div className="mb-3 flex flex-wrap items-center gap-3">
                <SearchInput value={query} onChange={setQuery} placeholder="Search by title or alt text" />
                <MutedText>
                  {total} image{total === 1 ? "" : "s"}{q ? ` match “${q}”` : ""}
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
                        {images.length === 0 && (
                          <Table.Row>
                            <Table.Cell colSpan={6} className="text-muted">
                              {q ? `No image matches “${q}”.` : "No images on this page."}
                            </Table.Cell>
                          </Table.Row>
                        )}
                        {images.map((img) => (
                          <Table.Row key={img.id}>
                            <Table.Cell>
                              <img
                                src={thumbURL(img)}
                                alt=""
                                loading="lazy"
                                className="size-10 rounded border border-border bg-surface-secondary object-cover"
                              />
                            </Table.Cell>
                            <Table.Cell className="font-medium">{img.title}</Table.Cell>
                            <Table.Cell>
                              {canEdit ? (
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
                              ) : (
                                img.alt_text || <span className="text-muted">—</span>
                              )}
                            </Table.Cell>
                            <Table.Cell className="text-muted">
                              {img.width}×{img.height}
                            </Table.Cell>
                            <Table.Cell className="text-muted">{img.size_kb}</Table.Cell>
                            <Table.Cell style={{ textAlign: "right" }}>
                              <div className="flex items-center justify-end gap-2">
                                <RowActions resource="media" target={{ id: img.id, label: img.title, type: img.mime }} />
                                <IconAction
                                  label={`Edit ${img.title}`}
                                  icon={<PencilIcon className="size-4" />}
                                  onPress={() => nav(`/media/${img.id}`)}
                                />
                                <IconAction label={`Open ${img.title} in a new tab`} icon={<ExternalLinkIcon className="size-4" />} href={img.file_url} />
                                <Allowed perm={PERM.mediaDelete}>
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
                                </Allowed>
                              </div>
                            </Table.Cell>
                          </Table.Row>
                        ))}
                      </Table.Body>
                    </Table.Content>
                  </Table.ScrollContainer>
                </Table>
              </TableSurface>

              <Pager page={page} totalPages={Math.max(1, Math.ceil(total / CHOOSER_PER_PAGE))} onPage={setPage} />

              {canEdit && <MutedText className="mt-3">Alt text saves when you leave the field. Images without alt text are outlined in amber.</MutedText>}
            </>
          )}
        </>
      )}
    </div>
  );
}
