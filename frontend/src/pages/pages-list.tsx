import { useCallback, useEffect, useState } from "react";
import { useSearchParams } from "react-router-dom";
import { Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { PageRow } from "../types";
import {
  ActionButton,
  EmptyState,
  ErrorBanner,
  ExternalLink,
  IconAction,
  IconLink,
  LinkButton,

  MutedText,
  PageHeader,
  RevisionStatus,
  TableSurface,
} from "../ui";
import { ChevronRightIcon, ExternalLinkIcon, PagesIcon, PencilIcon, PlusIcon } from "../icons";
import { humanizeContentType } from "../format";
import { useDocumentTitle } from "../hooks";

type ListData = { rows: PageRow[]; crumbs?: { label: string; url?: string; last?: boolean }[] };

// One level of the page tree (Wagtail explorer style): the top level shows the
// top-level pages, `?section=<id>` drills into a page's children.
export function PagesListPage() {
  const [params] = useSearchParams();
  const section = params.get("section");
  const [data, setData] = useState<ListData | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(() => {
    api
      .get<ListData>(`/pages${section ? `?parent_id=${section}` : ""}`)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load pages"));
  }, [section]);

  useEffect(() => {
    setData(null);
    setError("");
    load();
  }, [load]);

  const crumbs = data?.crumbs ?? [];
  const sectionCrumb = crumbs.length > 0 ? crumbs[crumbs.length - 1] : undefined;
  useDocumentTitle(section ? `Pages · ${sectionCrumb?.label ?? "section"}` : "Pages");

  const addChildPath = section ? `/pages/new?parent=${section}` : "/pages/new";

  return (
    <div>
      <PageHeader
        title="Pages"
        description={section && sectionCrumb ? `Browsing inside “${sectionCrumb.label}”` : "Everything published on the site, organised as a tree."}
        crumbs={crumbs.length > 1 ? crumbs : undefined}
      >
        <ActionButton to={addChildPath} icon={<PlusIcon className="size-4" />}>
          New page
        </ActionButton>
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      
      {data && data.rows.length === 0 && (
        <EmptyState
          icon={<PagesIcon className="size-5" />}
          title={section ? "This section has no pages yet" : "No pages yet"}
          description={
            section
              ? "Pages created here appear under this section in the tree."
              : "Create your first page — a homepage or a section to hold other pages."
          }
          action={
            <ActionButton to={addChildPath} icon={<PlusIcon className="size-4" />}>
              {section ? "Add a page here" : "Add a page"}
            </ActionButton>
          }
        />
      )}

      {data && data.rows.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Pages">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "220px" }}>Title</Table.Column>
                    <Table.Column style={{ minWidth: "140px" }}>Type</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>URL</Table.Column>
                    <Table.Column>Status</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.rows.map((r) => (
                      <Table.Row key={r.id}>
                        <Table.Cell>
                          <span className="flex flex-wrap items-baseline gap-2">
                            <LinkButton to={"/pages/" + r.id} className="font-medium">
                              {r.title || "(untitled)"}
                            </LinkButton>
                            {r.numchild > 0 && (
                              <span className="text-xs text-muted">
                                {r.numchild} sub-page{r.numchild === 1 ? "" : "s"}
                              </span>
                            )}
                          </span>
                        </Table.Cell>
                        <Table.Cell className="text-muted">{humanizeContentType(r.type)}</Table.Cell>
                        <Table.Cell>
                          {r.live ? (
                            <ExternalLink href={r.url || "/"} className="text-muted hover:text-accent hover:underline" title="Open the live page">
                              {r.url || "/"}
                            </ExternalLink>
                          ) : (
                            <span className="text-muted">{r.url || "/"}</span>
                          )}
                        </Table.Cell>
                        <Table.Cell>
                          <RevisionStatus status={r.live ? (r.has_unpublished_changes ? "published + draft" : "published") : "draft"} />
                        </Table.Cell>
                        <Table.Cell style={{ textAlign: "right" }}>
                          <div className="flex items-center justify-end gap-1">
                            {r.numchild > 0 && (
                              <IconLink
                                to={`/pages?section=${r.id}`}
                                label={`Open this section (${r.numchild} page${r.numchild === 1 ? "" : "s"})`}
                                icon={<ChevronRightIcon className="size-4" />}
                              />
                            )}
                            <IconLink
                              to={`/pages/new?parent=${r.id}`}
                              label={`Add a page under ${r.title || "this page"}`}
                              icon={<PlusIcon className="size-4" />}
                            />
                            <IconLink to={`/pages/${r.id}`} label={`Edit ${r.title || "page"}`} icon={<PencilIcon className="size-4" />} />
                            {r.live && (
                              <IconAction
                                label={`Open ${r.title || "page"} on the live site`}
                                icon={<ExternalLinkIcon className="size-4" />}
                                href={r.url || "/"}
                              />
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

          <MutedText className="mt-3">
            {data.rows.length} page{data.rows.length === 1 ? "" : "s"}
            {section ? " in this section" : " at the top level"}. Titles link to the editor; “+” adds a child page.
          </MutedText>
        </>
      )}
    </div>
  );
}
