import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, ConfirmAction, EmptyState, ErrorBanner, LinkButton, MutedText, PageHeader, Pager, SearchInput, TableSurface } from "../ui";
import { PlusIcon, SnippetIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";
import { CHOOSER_PER_PAGE } from "../blocks/chooserdata";

type ListData = { type_name: string; headers: string[]; rows: { id: number; cells: string[] }[]; total: number };

export function SnippetsListPage() {
  const { table: snippetTable } = useParams();
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const [query, setQuery] = useState("");
  const [q, setQ] = useState("");
  const [page, setPage] = useState(1);
  const toast = useToast();
  useDocumentTitle(data?.type_name ?? "Snippets");

  const load = useCallback(
    (search: string, p: number) => {
      const params = new URLSearchParams({ q: search, page: String(p), per_page: String(CHOOSER_PER_PAGE) });
      api
        .get<ListData>(`/snippets/${snippetTable}?${params.toString()}`)
        .then(setData)
        .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load snippets"));
    },
    [snippetTable]
  );

  useEffect(() => {
    load(q, page);
  }, [q, page, load]);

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
    api.del(`/snippets/${snippetTable}/${id}`).then(() => {
      toast("ok", "Snippet deleted");
      load(q, page);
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

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      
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
                          <div className="flex items-center justify-end gap-3">
                            <LinkButton to={`/snippets/${snippetTable}/${r.id}`} className="text-muted hover:text-accent">
                              Edit
                            </LinkButton>
                            <ConfirmAction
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
