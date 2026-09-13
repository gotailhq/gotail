import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { Card, Heading, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { ActionButton, ErrorBanner, Loading, MutedText, PageHeader, RevisionStatus, SectionTitle, TableSurface } from "../ui";

type Dash = {
  live_pages: number;
  images: number;
  users: number;
  snippets: { name: string; count: number }[];
  revisions: { page_id: number; title: string; path?: string; created_by: string; status: string; created_at: string }[];
};

// Relative time for the revision feed ("2 minutes ago", "yesterday", …).
function timeAgo(iso: string): string {
  const then = new Date(iso).getTime();
  if (Number.isNaN(then)) return iso;
  const min = Math.floor((Date.now() - then) / 60000);
  if (min < 1) return "just now";
  if (min < 60) return `${min} minute${min === 1 ? "" : "s"} ago`;
  const hrs = Math.floor(min / 60);
  if (hrs < 24) return `${hrs} hour${hrs === 1 ? "" : "s"} ago`;
  const days = Math.floor(hrs / 24);
  if (days === 1) return "yesterday";
  if (days < 7) return `${days} days ago`;
  return new Date(then).toLocaleDateString();
}

export function DashboardPage() {
  const [data, setData] = useState<Dash | null>(null);
  const [error, setError] = useState("");

  useEffect(() => {
    api.get<Dash>("/dashboard").then(setData).catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load dashboard"));
  }, []);

  if (error) return <ErrorBanner>{error}</ErrorBanner>;
  if (!data) return <Loading />;

  const stats = [
    { label: "Live pages", value: data.live_pages },
    { label: "Images", value: data.images },
    { label: "Users", value: data.users },
  ];

  return (
    <div>
      <PageHeader title="Dashboard">
        <ActionButton to="/pages/new">New page</ActionButton>
      </PageHeader>

      <div className="mb-5 grid gap-4 sm:grid-cols-3">
        {stats.map((s) => (
          <Card key={s.label}>
            <Card.Content className="flex flex-col">
              <Heading level={3}>{s.value}</Heading>
              <MutedText className="mt-1">{s.label}</MutedText>
            </Card.Content>
          </Card>
        ))}
      </div>

      {/* Snippet types are optional: a project without any registered type gets
          no empty section, just the revisions feed. */}
      {data.snippets.length > 0 && (
        <div className="mb-6">
          <SectionTitle>Snippets</SectionTitle>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Snippet types">
                  <Table.Header>
                    <Table.Column>Type</Table.Column>
                    <Table.Column style={{ textAlign: "right" }}>Count</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.snippets.map((s) => (
                      <Table.Row key={s.name}>
                        <Table.Cell>{s.name}</Table.Cell>
                        <Table.Cell className="text-muted" style={{ textAlign: "right" }}>
                          {s.count}
                        </Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>
        </div>
      )}

      <div>
        <SectionTitle>Recent revisions</SectionTitle>
        {data.revisions.length === 0 ? (
          <MutedText>No revisions yet.</MutedText>
        ) : (
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Recent revisions">
                  <Table.Header>
                    <Table.Column style={{ minWidth: "180px" }}>Page</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>Author</Table.Column>
                    <Table.Column>Status</Table.Column>
                    <Table.Column>When</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {data.revisions.map((r, i) => (
                      <Table.Row key={i}>
                        <Table.Cell>
                          <Link to={"/pages/" + r.page_id} className="font-medium text-blue-600 hover:underline">
                            {r.title}
                          </Link>
                        </Table.Cell>
                        <Table.Cell className="text-muted">{r.created_by || "—"}</Table.Cell>
                        <Table.Cell>
                          <RevisionStatus status={r.status} />
                        </Table.Cell>
                        <Table.Cell className="text-muted">{timeAgo(r.created_at)}</Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>
        )}
      </div>
    </div>
  );
}
