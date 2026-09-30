import { useState } from "react";
import { Chip, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { invalidateApi, useApiQuery } from "../query";
import { ActionButton, EmptyState, ErrorBanner, IconConfirmAction, IconLink, MutedText, PageHeader, TableSurface } from "../ui";
import { RowActions } from "../extension-actions";
import { LinkIcon, PencilIcon, PlusIcon, TrashIcon } from "../icons";
import { useToast } from "../toast";
import { useDocumentTitle } from "../hooks";

// One redirect as the API sends it (Go: admin/api_redirects.go). A row is a path
// on one site, and where a visitor to it is sent instead.
export type RedirectRow = {
  id: number;
  old_path: string;
  // to_kind says which of the two destinations this is, so a row can label
  // itself without comparing page_id and url.
  to_kind: "page" | "url";
  // to is what the row shows: the destination page's title, or the URL.
  to: string;
  to_url?: string;
  page_id: number | null;
  url: string;
  permanent: boolean;
  site_id: number;
  hostname?: string;
  created_at: string;
  // broken marks a destination page that was deleted or unpublished: the row is
  // stored, it can be fixed, and it serves nobody until then.
  broken?: boolean;
};

type ListData = { redirects: RedirectRow[] };

export function RedirectsPage() {
  const toast = useToast();
  useDocumentTitle("Redirects");

  // One cached answer for the redirects screen (see query.tsx): the list and the
  // redirect form's page chooser read /redirects, and a delete revalidates it.
  const { data, error, refetch } = useApiQuery<ListData>("/redirects");
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  const failed = error ? (error instanceof ApiError ? error.message : "Failed to load redirects") : "";
  const message = failed === dismissed ? "" : failed;

  const del = (id: number) =>
    api.del(`/redirects/${id}`).then(async () => {
      toast("ok", "Redirect deleted");
      // Every screen reading the redirects resource is now out of date.
      await invalidateApi("/redirects");
    });

  const redirects = data?.redirects ?? [];
  // Rows from every site arrive together, so the hostname is worth a column
  // only when there is more than one to tell apart — the same path on two hosts
  // is two different redirects.
  const showSite = new Set(redirects.map((r) => r.hostname ?? "")).size > 1;

  return (
    <div>
      <PageHeader
        title="Redirects"
        description={
          redirects.length > 0
            ? `${redirects.length} redirect${redirects.length === 1 ? "" : "s"}. Each one answers for a path that no longer resolves.`
            : "Keep an old URL working after the page behind it moved or went away."
        }
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Redirects" }]}
      >
        <ActionButton to="/settings/redirects/new" icon={<PlusIcon className="size-4" />}>
          New redirect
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

      {data && redirects.length === 0 && (
        <EmptyState
          icon={<LinkIcon className="size-5" />}
          title="No redirects yet"
          description="Nothing here is created for you: add a redirect by hand when a path that used to work should still take visitors somewhere."
          action={
            <ActionButton to="/settings/redirects/new" icon={<PlusIcon className="size-4" />}>
              New redirect
            </ActionButton>
          }
        />
      )}

      {data && redirects.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Redirects">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "200px" }}>Old path</Table.Column>
                    {showSite && <Table.Column style={{ minWidth: "140px" }}>Site</Table.Column>}
                    <Table.Column style={{ minWidth: "280px" }}>Destination</Table.Column>
                    <Table.Column style={{ minWidth: "120px" }}>Type</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {redirects.map((r) => (
                      <Table.Row key={r.id}>
                        <Table.Cell className="font-mono">{r.old_path}</Table.Cell>
                        {showSite && <Table.Cell className="text-muted">{r.hostname || "—"}</Table.Cell>}
                        <Table.Cell>
                          <span className="flex flex-wrap items-baseline gap-2">
                            {r.to_kind === "page" ? (
                              <span className="font-medium">{r.to}</span>
                            ) : (
                              <span className="break-all font-mono">{r.to}</span>
                            )}
                            <span className="rounded-full bg-surface-secondary px-2 py-0.5 text-[11px] text-muted">
                              {r.to_kind === "page" ? "page" : "url"}
                            </span>
                          </span>
                          {r.broken ? (
                            <p className="mt-1 text-xs text-danger">
                              The destination page is unpublished or no longer exists, so this redirect serves nobody until it
                              is fixed.
                            </p>
                          ) : (
                            r.to_url && <span className="mt-0.5 block font-mono text-xs text-muted">{r.to_url}</span>
                          )}
                        </Table.Cell>
                        <Table.Cell>
                          {r.permanent ? (
                            <Chip color="accent" variant="soft">
                              Permanent
                            </Chip>
                          ) : (
                            <Chip color="default" variant="soft">
                              Temporary
                            </Chip>
                          )}
                        </Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-1">
                            <RowActions resource="redirects" target={{ id: r.id, label: r.old_path, type: r.to_kind }} />
                            <IconLink
                              to={`/settings/redirects/${r.id}`}
                              label={`Edit the redirect for ${r.old_path}`}
                              icon={<PencilIcon className="size-4" />}
                            />
                            <IconConfirmAction
                              title="Delete redirect"
                              body={
                                <>
                                  <strong className="font-mono">{r.old_path}</strong> will stop redirecting, and visitors to it will
                                  get the usual not-found page. The path itself is untouched, so a redirect for it can be added
                                  again.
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

          <MutedText className="mt-3">
            A redirect answers only for the site it belongs to, and only while no live page serves its old path — a page that
            resolves always wins.
          </MutedText>
        </>
      )}
    </div>
  );
}
