import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { ActionButton, EmptyState, ErrorBanner, IconConfirmAction, IconLink, LinkButton, MutedText, PageHeader, Pager, SearchInput, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { PencilIcon, PlusIcon, SnippetIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";
import { CHOOSER_PER_PAGE } from "../blocks/chooserdata";

type ListData = { type_name: string; headers: string[]; rows: { id: number; cells: string[] }[]; total: number };

export function SnippetsListPage() {
  const { table: snippetTable } = useParams();
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  // One search and one page is one URL, so each is its own cached answer (see
  // query.tsx) and going back to a page paints from the cache.
  const params = new URLSearchParams({ q, page: String(page), per_page: String(CHOOSER_PER_PAGE) });
  const { data, error: loadError, refetch } = useApiQuery<ListData>(`/snippets/${snippetTable}?${params.toString()}`);
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load snippets") : "";
  const message = failed === dismissed ? "" : failed;
  const toast = useToast();
  useDocumentTitle(data?.type_name ?? "Snippets");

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

  const del = (id: number) =>
    api.del(`/snippets/${snippetTable}/${id}`).then(async () => {
      toast("ok", "Snippet deleted");
      // Every entry count and listing of this type is now out of date.
      await invalidateApi("/snippets");
    });

  const rows = data?.rows ?? [];
  const total = data?.total ?? 0;
  const name = data?.type_name ?? "Snippets";
  const singular = name.endsWith("s") ? name.slice(0, -1).toLowerCase() : name.toLowerCase();
  const newPath = `/snippets/${snippetTable}/new`;

  return (
    <div>
      <PageHeader
        title={name}
        description={
          total > 0
            ? `${total} entr${total === 1 ? "y" : "ies"} available to pages and blocks.`
            : "Reusable content that can be picked from pages and StreamField blocks."
        }
      >
        <ActionButton to={newPath} icon={<PlusIcon className="size-4" />}>
          Add {singular}
        </ActionButton>
      </PageHeader>

      {message && (
        <ErrorBanner onDismiss={() => setDismissed(message)}>
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}
      
      {data && total === 0 && (
        <EmptyState
          icon={<SnippetIcon className="size-5" />}
          title={`No ${name.toLowerCase()} yet`}
          description="Snippets are edited in place and stay in sync everywhere they are used."
          action={
            <ActionButton to={newPath} icon={<PlusIcon className="size-4" />}>
              Add {singular}
            </ActionButton>
          }
        />
      )}

      {data && total > 0 && (
        <>
          <div className="mb-3 flex flex-wrap items-center gap-3">
            <SearchInput value={query} onChange={setQuery} placeholder={`Search ${name.toLowerCase()}`} />
            <MutedText>
              {total} entr{total === 1 ? "y" : "ies"}{q ? ` match “${q}”` : ""}
            </MutedText>
          </div>

          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label={name}>
                  <Table.Header>
                    {data.headers.map((h, i) => (
                      <Table.Column key={h} isRowHeader={i === 0} style={{ minWidth: "160px" }}>
                        {h}
                      </Table.Column>
                    ))}
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {rows.length === 0 && (
                        <Table.Row>
                          <Table.Cell colSpan={(data.headers?.length ?? 1) + 1} className="text-muted">
                            {q ? `No match for “${q}”.` : "Nothing on this page."}
                          </Table.Cell>
                        </Table.Row>
                      )}
                      {rows.map((r) => (
                      <Table.Row key={r.id}>
                        {r.cells.map((cell, i) => (
                          <Table.Cell key={i} className={i === 0 ? "font-medium" : "text-muted"}>
                            {i === 0 ? <LinkButton to={`/snippets/${snippetTable}/${r.id}`}>{cell || "(untitled)"}</LinkButton> : cell}
                          </Table.Cell>
                        ))}
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-1">
                            <RowActions resource="snippets" target={{ id: r.id, label: r.cells[0] || singular, type: snippetTable }} />
                            <IconLink to={`/snippets/${snippetTable}/${r.id}`} label={`Edit ${r.cells[0] || singular}`} icon={<PencilIcon className="size-4" />} />
                            <IconConfirmAction
                              title={`Delete ${singular}`}
                              body={
                                <>
                                  This {singular} will be removed. Content that references it will lose it. This cannot be undone.
                                </>
                              }
                              label="Delete"
                              icon={<TrashIcon className="size-4" />}
                              action={() => del(r.id)}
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

          <MutedText className="mt-3">
            {total} entr{total === 1 ? "y" : "ies"}. Titles link to the editor.
          </MutedText>
        </>
      )}
    </div>
  );
}
