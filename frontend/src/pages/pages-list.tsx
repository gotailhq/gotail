import { useCallback, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { PageRow } from "../types";
import { ActionButton, Crumbs, ErrorBanner, LinkButton, Loading, MutedText, PageHeader, RevisionStatus, TableSurface } from "../ui";

type ListData = { rows: PageRow[]; crumbs?: { label: string; url?: string; last?: boolean }[] };

export function PagesListPage() {
  const [params] = useSearchParams();
  const section = params.get("section");
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api.get<ListData>(`/pages${section ? `?parent_id=${section}` : ""}`).then(setData).catch((e) =>
      setError(e instanceof ApiError ? e.message : "Failed to load pages"),
    );
  }, [section]);

  useEffect(() => {
    setData(null);
    load();
  }, [load]);

  const crumbs = data?.crumbs ?? [];

  return (
    <div>
      <PageHeader title="Pages">
        <ActionButton to="/pages/new">New page</ActionButton>
      </PageHeader>

      {crumbs.length > 1 && (
        <div className="mb-4">
          <Crumbs crumbs={crumbs} />
        </div>
      )}

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}

      {data && (
        <TableSurface>
          <Table variant="secondary">
            <Table.ScrollContainer>
              <Table.Content aria-label="Pages">
                <Table.Header>
                  <Table.Column style={{ minWidth: "200px" }}>Title</Table.Column>
                  <Table.Column style={{ minWidth: "150px" }}>Type</Table.Column>
                  <Table.Column style={{ minWidth: "200px" }}>URL</Table.Column>
                  <Table.Column>Status</Table.Column>
                  <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                </Table.Header>
                <Table.Body>
                  {data.rows.length === 0 && (
                    <Table.Row>
                      <Table.Cell colSpan={5} className="text-muted">
                        No pages at this level.
                      </Table.Cell>
                    </Table.Row>
                  )}
                  {data.rows.map((r) => (
                    <Table.Row key={r.id}>
                      <Table.Cell>
                        <LinkButton to={"/pages/" + r.id}>{r.title || "(untitled)"}</LinkButton>
                      </Table.Cell>
                      <Table.Cell className="text-muted">{r.type}</Table.Cell>
                      <Table.Cell className="text-muted">{r.url || "/"}</Table.Cell>
                      <Table.Cell>
                        <RevisionStatus status={r.live ? (r.has_unpublished_changes ? "published + draft" : "published") : "draft"} />
                      </Table.Cell>
                      <Table.Cell style={{ textAlign: "right" }}>
                        <div className="flex items-center justify-end gap-4">
                          <LinkButton to={`/pages/${r.id}`} className="text-muted">
                            Edit
                          </LinkButton>
                          {r.numchild > 0 && (
                            <LinkButton to={`/pages?section=${r.id}`} title="Open this section">
                              ›
                            </LinkButton>
                          )}
                        </div>
                      </Table.Cell>
                    </Table.Row>
                  ))}
                </Table.Body>
              </Table.Content>
            </Table.ScrollContainer>
          </Table>
        </TableSurface>
      )}

      {data && data.rows.length > 0 && (
        <MutedText className="mt-3">
          {data.rows.length} page{data.rows.length === 1 ? "" : "s"}
          {section ? " in this section" : ""}.
        </MutedText>
      )}
    </div>
  );
}
