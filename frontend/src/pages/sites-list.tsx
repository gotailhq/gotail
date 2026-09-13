import { useCallback, useEffect, useState } from "react";
import { Chip, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { SiteRow } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, LinkButton, Loading, MutedText, PageHeader, TableSurface } from "../ui";
import { useToast } from "../toast";

type ListData = { sites: SiteRow[] };

export function SitesListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();

  const load = useCallback(() => {
    api.get<ListData>("/sites").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load sites"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const del = (id: number) =>
    api.del(`/sites/${id}`).then(() => {
      toast("ok", "Site deleted");
      load();
    });

  return (
    <div>
      <PageHeader title="Sites">
        <ActionButton to="/settings/sites/new">Add site</ActionButton>
      </PageHeader>

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {!data && !error && <Loading />}

      {data && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Sites">
                  <Table.Header>
                    <Table.Column style={{ minWidth: "160px" }}>Hostname</Table.Column>
                    <Table.Column style={{ minWidth: "140px" }}>Site name</Table.Column>
                    <Table.Column>Port</Table.Column>
                    <Table.Column>Default</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>Root page</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.sites.length === 0 && (
                      <Table.Row>
                        <Table.Cell colSpan={6} className="text-muted">
                          No sites yet.
                        </Table.Cell>
                      </Table.Row>
                    )}
                    {data.sites.map((s) => (
                      <Table.Row key={s.id}>
                        <Table.Cell className="font-medium">{s.hostname}</Table.Cell>
                        <Table.Cell className="text-muted">{s.site_name || "—"}</Table.Cell>
                        <Table.Cell className="text-muted">{s.port}</Table.Cell>
                        <Table.Cell>{s.is_default_site ? <Chip color="accent" variant="soft">Default</Chip> : <span className="text-muted">—</span>}</Table.Cell>
                        <Table.Cell className="text-muted">{s.root_page_title || "—"}</Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-4">
                            <LinkButton to={`/settings/sites/${s.id}`} className="text-muted">
                              Edit
                            </LinkButton>
                            <ConfirmAction title="Delete site" body="Delete this site? Pages served from it will become unreachable." label="Delete" action={() => del(s.id)} />
                          </div>
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          {data.sites.length > 0 && (
            <MutedText className="mt-3">
              {data.sites.length} site{data.sites.length === 1 ? "" : "s"}. Each site is served on its own hostname and port.
            </MutedText>
          )}
        </>
      )}
    </div>
  );
}
