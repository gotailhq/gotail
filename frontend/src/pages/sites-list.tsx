import { useCallback, useEffect, useState } from "react";
import { Chip, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { SiteRow } from "../types";
import { ActionButton, EmptyState, ErrorBanner, IconConfirmAction, IconLink, MutedText, PageHeader, TableSurface } from "../ui";
import { GlobeIcon, PencilIcon, PlusIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";

type ListData = { sites: SiteRow[] };

export function SitesListPage() {
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");
  const toast = useToast();
  useDocumentTitle("Sites");

  const load = useCallback(() => {
    api
      .get<ListData>("/sites")
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load sites"));
  }, []);

  useEffect(() => {
    load();
  }, [load]);

  const del = (id: number) =>
    api.del(`/sites/${id}`).then(() => {
      toast("ok", "Site deleted");
      load();
    });

  const sites = data?.sites ?? [];

  return (
    <div>
      <PageHeader
        title="Sites"
        description={
          sites.length > 0
            ? `${sites.length} site${sites.length === 1 ? "" : "s"}. Each hostname serves its own page tree.`
            : "Serve several hostnames from one goTail project."
        }
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Sites" }]}
      >
        <ActionButton to="/settings/sites/new" icon={<PlusIcon className="size-4" />}>
          Add site
        </ActionButton>
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      
      {data && sites.length === 0 && (
        <EmptyState
          icon={<GlobeIcon className="size-5" />}
          title="No sites configured"
          description="Without a site, pages are served from the default route. Add a site to bind a hostname to a page tree."
          action={
            <ActionButton to="/settings/sites/new" icon={<PlusIcon className="size-4" />}>
              Add site
            </ActionButton>
          }
        />
      )}

      {data && sites.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Sites">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "180px" }}>Hostname</Table.Column>
                    <Table.Column style={{ minWidth: "160px" }}>Site name</Table.Column>
                    <Table.Column>Port</Table.Column>
                    <Table.Column>Default</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>Root page</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {sites.map((s) => (
                      <Table.Row key={s.id}>
                        <Table.Cell className="font-medium">{s.hostname}</Table.Cell>
                        <Table.Cell className="text-muted">{s.site_name || "—"}</Table.Cell>
                        <Table.Cell className="text-muted">{s.port || "—"}</Table.Cell>
                        <Table.Cell>
                          {s.is_default_site ? (
                            <Chip color="accent" variant="soft">
                              Default
                            </Chip>
                          ) : (
                            <span className="text-muted">—</span>
                          )}
                        </Table.Cell>
                        <Table.Cell className="text-muted">{s.root_page_title || "—"}</Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-1">
                            <IconLink to={`/settings/sites/${s.id}`} label={`Edit ${s.hostname}`} icon={<PencilIcon className="size-4" />} />
                            <IconConfirmAction
                              title="Delete site"
                              body={
                                <>
                                  <strong>{s.hostname}</strong> will stop serving pages. Pages themselves are kept and can be served by
                                  another site.
                                </>
                              }
                              label="Delete"
                              icon={<TrashIcon className="size-4" />}
                              action={() => del(s.id)}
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

          <MutedText className="mt-3">
            Requests are matched on the exact hostname; the default site answers everything else.
          </MutedText>
        </>
      )}
    </div>
  );
}
