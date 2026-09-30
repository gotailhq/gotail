import { useEffect, useState } from "react";
import { Button, Card, Input, Label, Table, TextField } from "@heroui/react";
import { useNavigate } from "react-router-dom";
import { api, ApiError, uploadDocument } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import type { MediaDocument } from "../types";
import { ConfirmAction, EmptyState, ErrorBanner, IconAction, MutedText, PageHeader, Pager, SearchInput, SectionTitle, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { ExternalLinkIcon, FileIcon, PencilIcon, TrashIcon, UploadIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";
import { fileSize } from "../format";
import { CHOOSER_PER_PAGE } from "../blocks/chooserdata";

type ListData = { documents: MediaDocument[]; total: number };

function extOf(url: string) {
  const i = url.lastIndexOf(".");
  return i > 0 ? url.slice(i + 1).toUpperCase() : "";
}

export function DocumentsListPage() {
  const [error, setError] = useState("");
  const [file, setFile] = useState<File | null>(null);
  const [title, setTitle] = useState("");
  const [busy, setBusy] = useState(false);
  const [dragging, setDragging] = useState(false);
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const toast = useToast();
  const nav = useNavigate();
  useDocumentTitle("Documents");

  // One cached answer per URL — ?q=…&page=… — so the search box and the pager
  // each address their own entry, and a page already visited paints from the
  // cache while it revalidates. A write invalidates the resource (see below).
  const params = new URLSearchParams({ q, page: String(page), per_page: String(CHOOSER_PER_PAGE) });
  const { data, error: loadError } = useApiQuery<ListData>(`/documents?${params.toString()}`);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load documents") : error;
  const message = failed === dismissed ? "" : failed;

  // Debounced search: typing settles into q, which restarts at page 1.
  useEffect(() => {
    const t = setTimeout(() => {
      const next = query.trim();
      if (next !== q) {
        setQ(next);
        setPage(1);
      }
    }, 300);
    return () => clearTimeout(t);
  }, [query, q]);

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
      await uploadDocument(file, title);
      toast("ok", `“${title || file.name}” uploaded`);
      setFile(null);
      setTitle("");
      // Every listing of the library — this page included — is now out of date.
      await invalidateApi("/documents");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Upload failed");
    } finally {
      setBusy(false);
    }
  }

  async function rename(id: number, newTitle: string) {
    try {
      await api.put(`/documents/${id}`, { title: newTitle });
      toast("ok", "Title saved");
      // The cached listing the editor is looking at would otherwise keep the
      // old title.
      await invalidateApi("/documents");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Failed to save title");
    }
  }

  async function del(id: number) {
    try {
      await api.del(`/documents/${id}`);
      toast("ok", "Document deleted");
      await invalidateApi("/documents");
    } catch (err) {
      setError(err instanceof ApiError ? err.message : "Delete failed");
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

      {message && <ErrorBanner onDismiss={() => setDismissed(message)}>{message}</ErrorBanner>}

      {data && (
        <>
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

          {total === 0 ? (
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
                            </Table.Cell>
                            <Table.Cell className="text-muted">{doc.size_kb}</Table.Cell>
                            <Table.Cell style={{ textAlign: "right" }}>
                              <div className="flex items-center justify-end gap-2">
                                <RowActions resource="documents" target={{ id: doc.id, label: doc.title }} />
                                <IconAction
                                  label={`Edit ${doc.title}`}
                                  icon={<PencilIcon className="size-4" />}
                                  onPress={() => nav(`/documents/${doc.id}`)}
                                />
                                <IconAction label={`Download ${doc.title}`} icon={<ExternalLinkIcon className="size-4" />} href={doc.file_url} />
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

              <MutedText className="mt-3">Rename a document by editing its title in place; changes save when you leave the field.</MutedText>
            </>
          )}
        </>
      )}
    </div>
  );
}
