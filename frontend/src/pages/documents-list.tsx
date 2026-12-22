import { useState } from "react";
import { Button, Card, Input, Label, Table, TextField } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { useNavigate } from "react-router-dom";
import { Allowed, PERM, useCan } from "../auth";
import { api, uploadDocument } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import type { MediaDocument } from "../types";
import { ConfirmAction, EmptyState, FailureBanner, IconAction, MutedText, PageHeader, Pager, SearchInput, SectionTitle, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { ExternalLinkIcon, FileIcon, PencilIcon, TrashIcon, UploadIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useFailure, useListSearch } from "../hooks";
import { fileSize, titleFromFile } from "../format";
import { CHOOSER_PER_PAGE, listParams } from "../blocks/chooserdata";

type ListData = { documents: MediaDocument[]; total: number };

function extOf(url: string) {
  const i = url.lastIndexOf(".");
  return i > 0 ? url.slice(i + 1).toUpperCase() : "";
}

export function DocumentsListPage() {
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [dragging, setDragging] = useState(false);
  const { query, setQuery, q, page, setPage } = useListSearch();
  const toast = useToast();
  const canEdit = useCan()(PERM.mediaEdit);
  const nav = useNavigate();
  useDocumentTitle("Documents");

  const { data, error: loadError } = useApiQuery<ListData>(`/documents?${listParams(q, page)}`, { placeholderData: keepPreviousData });
  const failure = useFailure(loadError, "Failed to load documents");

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
      await uploadDocument(file, title);
      toast("ok", `“${title || file.name}” uploaded`);
      setFile(null);
      setTitle("");
      await invalidateApi("/documents");
    } catch (err) {
      failure.show(err, "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  async function rename(id: number, newTitle: string) {
    try {
      await api.put(`/documents/${id}`, { title: newTitle });
      toast("ok", "Title saved");
      await invalidateApi("/documents");
    } catch (err) {
      failure.show(err, "Failed to save title");
    }
  }

  async function del(id: number) {
    try {
      await api.del(`/documents/${id}`);
      toast("ok", "Document deleted");
      await invalidateApi("/documents");
    } catch (err) {
      failure.show(err, "Delete failed");
    }
  }

  const documents = data?.documents ?? [];
  const total = data?.total ?? 0;

  return (
    <div>
      <PageHeader
        title="Documents"
        description={
          total > 0
            ? `${total} document${total === 1 ? "" : "s"} in the library.`
            : "Upload files once and link them from pages and blocks."
        }
      />

      <FailureBanner failure={failure} />

      {data && (
        <>
          <Allowed perm={PERM.mediaUpload}>
            <Card className="mb-6">
              <Card.Header>
                <SectionTitle>Upload a document</SectionTitle>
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
                        "Drag a file here, or choose a file"
                      )}
                    </p>
                    <label htmlFor="document-file" className="cursor-pointer text-sm font-medium text-accent hover:underline">
                      {file ? "Choose a different file" : "Browse files"}
                    </label>
                    <input
                      id="document-file"
                      type="file"
                      accept=".pdf,.doc,.docx,.xls,.xlsx,.ppt,.pptx,.rtf,.txt,.md,.csv,.zip"
                      className="sr-only"
                      onChange={(e) => pickFile(e.target.files?.[0] ?? null)}
                    />
                    <MutedText>PDF, Word, Excel, PowerPoint, plain text or an archive.</MutedText>
                  </div>

                  <div className="flex flex-wrap items-end gap-3">
                    <TextField className="min-w-56 flex-1" value={title} onChange={setTitle}>
                      <Label>Title</Label>
                      <Input placeholder="How the document is listed in the library" />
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
              icon={<FileIcon className="size-5" />}
              title="No documents yet"
              description="Uploaded documents can be picked in StreamField blocks and document fields."
            />
          ) : (
            <>
              <div className="mb-3 flex flex-wrap items-center gap-3">
                <SearchInput value={query} onChange={setQuery} placeholder="Search by title" />
                <MutedText>
                  {total} document{total === 1 ? "" : "s"}{q ? ` match “${q}”` : ""}
                </MutedText>
              </div>

              <TableSurface>
                <Table variant="secondary">
                  <Table.ScrollContainer>
                    <Table.Content aria-label="Documents">
                      <Table.Header>
                        <Table.Column style={{ minWidth: "64px" }}>Type</Table.Column>
                        <Table.Column isRowHeader style={{ minWidth: "200px" }}>Title</Table.Column>
                        <Table.Column>Size</Table.Column>
                        <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                      </Table.Header>
                      <Table.Body>
                        {documents.length === 0 && (
                          <Table.Row>
                            <Table.Cell colSpan={4} className="text-muted">
                              {q ? `No document matches “${q}”.` : "No documents on this page."}
                            </Table.Cell>
                          </Table.Row>
                        )}
                        {documents.map((doc) => (
                          <Table.Row key={doc.id}>
                            <Table.Cell>
                              <span className="inline-flex items-center gap-1.5 rounded-md border border-border bg-surface-secondary px-2 py-0.5 text-xs font-medium">
                                <FileIcon className="size-3.5" />
                                {extOf(doc.file_url) || "FILE"}
                              </span>
                            </Table.Cell>
                            <Table.Cell>
                              {canEdit ? (
                                <input
                                  defaultValue={doc.title}
                                  aria-label={`Title for ${doc.title}`}
                                  onBlur={(e) => {
                                    const v = e.target.value.trim();
                                    if (v && v !== doc.title) void rename(doc.id, v);
                                  }}
                                  placeholder="Untitled"
                                  className="w-full min-w-48 rounded-md border border-border bg-field px-2 py-1 text-sm font-medium text-foreground outline-none focus:ring-2 focus:ring-focus"
                                />
                              ) : (
                                doc.title || <span className="text-muted">—</span>
                              )}
                            </Table.Cell>
                            <Table.Cell className="text-muted">{doc.size_kb}</Table.Cell>
                            <Table.Cell style={{ textAlign: "right" }}>
                              <div className="flex items-center justify-end gap-2">
                                <RowActions resource="documents" target={{ id: doc.id, label: doc.title, type: doc.mime }} />
                                <IconAction
                                  label={`Edit ${doc.title}`}
                                  icon={<PencilIcon className="size-4" />}
                                  onPress={() => nav(`/documents/${doc.id}`)}
                                />
                                <IconAction label={`Download ${doc.title}`} icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
                                <Allowed perm={PERM.mediaDelete}>
                                  <ConfirmAction
                                    title="Delete document"
                                    body={
                                      <>
                                        <strong>{doc.title}</strong> will be removed from the library. Pages and blocks that reference it
                                        will lose the link.
                                      </>
                                    }
                                    label="Delete"
                                    icon={<TrashIcon className="size-4" />}
                                    action={() => del(doc.id)}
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

              {canEdit && <MutedText className="mt-3">Rename a document by editing its title in place; changes save when you leave the field.</MutedText>}
            </>
          )}
        </>
      )}
    </div>
  );
}
