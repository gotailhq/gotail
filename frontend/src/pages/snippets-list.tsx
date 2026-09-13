import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, ConfirmAction, ErrorBanner, LinkButton, Loading, MutedText, PageHeader, TableSurface } from "../ui";
import { useToast } from "../toast";

type ListData = { type_name: string; headers: string[]; rows: { id: number; cells: string[] }[] };

export function SnippetsListPage() {
  const { table: snippetTable } = useParams();
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>(`/snippets/${snippetTable}`).then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load snippets"));
  }, [snippetTable]);

  useEffect(() => {
    load();
  }, [load]);

  const del = (id: number) =>
    api.del(`/snippets/${snippetTable}/${id}`).then(() => {
      toast("ok", "Snippet deleted");
      load();
    });

  return (
    <div>
      <PageHeader title={data?.type_name ?? "Snippets"}>
        <ActionButton to={`/snippets/${snippetTable}/new`}>Add snippet</ActionButton>
      </PageHeader>

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}

      {data && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Snippets">
                  <Table.Header>
                    {data.headers.map((h) => (
                      <Table.Column key={h} style={{ minWidth: "160px" }}>{h}</Table.Column>
                    ))}
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.rows.length === 0 && (
                      <Table.Row>
                        <Table.Cell colSpan={data.headers.length + 1} className="text-muted">
                          No snippets yet.
                        </Table.Cell>
                      </Table.Row>
                    )}
                    {data.rows.map((r) => (
                      <Table.Row key={r.id}>
                        {r.cells.map((cell, i) => (
                          <Table.Cell key={i} className={i === 0 ? "font-medium" : "text-muted"}>
                            {cell}
                          </Table.Cell>
                        ))}
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-4">
                            <LinkButton to={`/snippets/${snippetTable}/${r.id}`} className="text-muted">
                              Edit
                            </LinkButton>
                            <ConfirmAction title="Delete snippet" body="Delete this snippet? This cannot be undone." label="Delete" action={() => del(r.id)} />
                          </div>
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          {data.rows.length > 0 && (
            <MutedText className="mt-3">
              {data.rows.length} snippet{data.rows.length === 1 ? "" : "s"}.
            </MutedText>
          )}
        </>
      )}
    </div>
  );
}
