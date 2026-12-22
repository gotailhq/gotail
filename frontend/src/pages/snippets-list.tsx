import { keepPreviousData } from "@tanstack/react-query";
import { useParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { ActionButton, EmptyState, FailureBanner, IconConfirmAction, IconLink, LinkButton, MutedText, PageHeader, Pager, SearchInput, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { PencilIcon, PlusIcon, SnippetIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle, useFailure, useListSearch } from "../hooks";
import { CHOOSER_PER_PAGE, listParams } from "../blocks/chooserdata";

type ListData = { type_name: string; headers: string[]; rows: { id: number; cells: string[] }[]; total: number };

export function SnippetsListPage() {
  const { table: snippetTable } = useParams();
  const { query, setQuery, q, page, setPage } = useListSearch();
  const { data, error: loadError, refetch } = useApiQuery<ListData>(`/snippets/${snippetTable}?${listParams(q, page)}`, {
    placeholderData: keepPreviousData,
  });
  const failure = useFailure(loadError, "Failed to load snippets");
  const toast = useToast();
  useDocumentTitle(data?.type_name ?? "Snippets");

  const del = (id: number) =>
    api.del(`/snippets/${snippetTable}/${id}`).then(async () => {
      toast("ok", "Snippet deleted");
      await invalidateApi("/snippets");
    });

  const rows = data?.rows ?? [];
  const total = data?.total ?? 0;
  const name = data?.type_name ?? "Snippets";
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
        <Allowed perm={PERM.snippetCreate}>
          <ActionButton to={newPath} icon={<PlusIcon className="size-4" />}>
            Add entry
          </ActionButton>
        </Allowed>
      </PageHeader>

      <FailureBanner failure={failure} retry={refetch} />
      
      {data && total === 0 && !q && (
        <EmptyState
          icon={<SnippetIcon className="size-5" />}
          title={`No ${name.toLowerCase()} yet`}
          description="Snippets are edited in place and stay in sync everywhere they are used."
          action={
            <Allowed perm={PERM.snippetCreate}>
              <ActionButton to={newPath} icon={<PlusIcon className="size-4" />}>
                Add entry
              </ActionButton>
            </Allowed>
          }
        />
      )}

      {data && (total > 0 || q) && (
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
                            <RowActions resource="snippets" target={{ id: r.id, label: r.cells[0] || "entry", type: snippetTable }} />
                            <IconLink to={`/snippets/${snippetTable}/${r.id}`} label={`Edit ${r.cells[0] || "entry"}`} icon={<PencilIcon className="size-4" />} />
                            <Allowed perm={PERM.snippetDelete}>
                              <IconConfirmAction
                                title="Delete this entry?"
                                body={
                                  <>
                                    This entry will be removed. Content that references it will lose it. This cannot be undone.
                                  </>
                                }
                                label="Delete"
                                icon={<TrashIcon className="size-4" />}
                                action={() => del(r.id)}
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

          <MutedText className="mt-3">
            {total} entr{total === 1 ? "y" : "ies"}. Titles link to the editor.
          </MutedText>
        </>
      )}
    </div>
  );
}
