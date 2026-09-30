import { Link } from "react-router-dom";
import { Table } from "@heroui/react";
import { ApiError } from "../api";
import { useApiQuery } from "../query";
import { ActionButton, EmptyState, ErrorBanner, MutedText, PageHeader, RevisionStatus, SectionTitle, StatCard, TableSurface } from "../ui";
import { ExtensionCards, Slot } from "../extensions";
import { FileIcon, HistoryIcon, ImageIcon, PagesIcon, SnippetIcon } from "../icons";
import { useAuth } from "../auth";
import { useDocumentTitle } from "../hooks";
import { parseServerTime, humanizeContentType, timeAgo } from "../format";
import { useSnippetTypes } from "../blocks/chooserdata";

type Dash = {
  live_pages: number;
  images: number;
  documents: number;
  snippets: { name: string; count: number }[];
  revisions: { page_id: number; title: string; path?: string; created_by: string; status: string; created_at: string }[];
};

export function DashboardPage() {
  const { user, siteName } = useAuth();
  useDocumentTitle("Dashboard");

  // The dashboard summary is server state like any other screen's (see
  // query.tsx): the path is the cache key, and the snippets screen reads the
  // same one.
  const { data, error: loadError } = useApiQuery<Dash>("/dashboard");
  // Snippet counts arrive as display names; the registered types add the table
  // an editor can click through to.
  const snippetTypes = useSnippetTypes();
  const error = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the dashboard") : "";

  if (error) return <ErrorBanner>{error}</ErrorBanner>;
  if (!data) return null;

  const tableFor = (displayName: string) => snippetTypes.find((t) => t.display_name === displayName);
  // A revision whose page no longer exists comes back titled with its content
  // type ("models.ArticlePage"), which is not something to show an editor.
  const revisionTitle = (r: { title: string; page_id: number }) =>
    !r.title ? `Page #${r.page_id}` : /^[a-z0-9_]+\.[A-Z]/.test(r.title) ? humanizeContentType(r.title) : r.title;

  const stats = [
    { label: data.live_pages === 1 ? "Live page" : "Live pages", value: data.live_pages, to: "/pages", icon: <PagesIcon className="size-6" /> },
    { label: data.images === 1 ? "Image" : "Images", value: data.images, to: "/media", icon: <ImageIcon className="size-6" /> },
    { label: data.documents === 1 ? "Document" : "Documents", value: data.documents, to: "/documents", icon: <FileIcon className="size-6" /> },
  ];

  return (
    <div>
      <PageHeader
        title="Dashboard"
        description={`Welcome back${siteName ? ` to ${siteName}` : ""}${user ? ` — signed in as ${user.email}` : ""}.`}
      />

      <div className="mb-6 grid gap-4 sm:grid-cols-3">
        {stats.map((s) => (
          <StatCard key={s.label} label={s.label} value={s.value} to={s.to} icon={s.icon} />
        ))}
      </div>

      {/* A place a script can add to, without registering a card of its own. */}
      <Slot name="dashboard.afterStats" />

      {/* Cards a script registered (see extensions.tsx). */}
      <ExtensionCards />

      {/* Snippet types are optional: a project without any registered type gets
          no empty section, just the revisions feed. */}
      {data.snippets.length > 0 && (
        <div className="mb-8">
          <SectionTitle
            action={
              <ActionButton to="/snippets" variant="ghost">
                View all
              </ActionButton>
            }
          >
            Snippets
          </SectionTitle>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Snippet types">
                  <Table.Header>
                    <Table.Column isRowHeader>Type</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Entries</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.snippets.map((s) => {
                      const type = tableFor(s.name);
                      return (
                        <Table.Row key={s.name}>
                          <Table.Cell>
                            {type ? (
                              <span className="inline-flex items-center gap-2">
                                {type.icon === null ? (
                                  <SnippetIcon className="size-4 shrink-0 text-muted" />
                                ) : type.icon ? (
                                  <img src={type.icon} alt="" className="size-4 shrink-0" />
                                ) : null}
                                <Link to={`/snippets/${type.table}`} className="font-medium text-accent hover:underline">
                                  {s.name}
                                </Link>
                              </span>
                            ) : (
                              s.name
                            )}
                          </Table.Cell>
                          <Table.Cell className="text-muted" style={{ textAlign: "right" }}>
                            {s.count}
                          </Table.Cell>
                        </Table.Row>
                      );
                    })}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>
        </div>
      )}

      <div>
        <SectionTitle>Recent activity</SectionTitle>
        {data.revisions.length === 0 ? (
          <EmptyState
            icon={<HistoryIcon className="size-5" />}
            title="Nothing has been edited yet"
            description="Every save and publish is recorded here, so you can always see who changed what and roll back."
            action={<ActionButton to="/pages" variant="outline">Go to pages</ActionButton>}
          />
        ) : (
          <>
            <TableSurface>
              <Table variant="secondary">
                <Table.ScrollContainer>
                  <Table.Content aria-label="Recent revisions">
                    <Table.Header>
                      <Table.Column isRowHeader style={{ minWidth: "200px" }}>Page</Table.Column>
                      <Table.Column style={{ minWidth: "150px" }}>Author</Table.Column>
                      <Table.Column>Status</Table.Column>
                      <Table.Column>When</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {data.revisions.map((r, i) => (
                        <Table.Row key={i}>
                          <Table.Cell>
                            <Link to={"/pages/" + r.page_id} className="font-medium text-accent hover:underline">
                              {revisionTitle(r)}
                            </Link>
                          </Table.Cell>
                          <Table.Cell className="text-muted">{r.created_by || "—"}</Table.Cell>
                          <Table.Cell>
                            <RevisionStatus status={r.status} />
                          </Table.Cell>
                          <Table.Cell className="text-muted">
                            <span title={r.created_at}>{timeAgo(parseServerTime(r.created_at))}</span>
                          </Table.Cell>
                        </Table.Row>
                      ))}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            </TableSurface>
            <MutedText className="mt-3">The five most recent edits across the site.</MutedText>
          </>
        )}
      </div>
    </div>
  );
}
