import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Button, Card, Chip, ListBox, Select, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { DiffResult, RevisionListData } from "../types";
import {
  ActionButton,
  ConfirmAction,
  EmptyState,
  ErrorBanner,

  MutedText,
  PageHeader,
  RevisionStatus,
  SectionTitle,
  SuccessBanner,
  TableSurface,
} from "../ui";
import { HistoryIcon } from "../icons";
import { formatDateTime, parseServerTime, timeAgo } from "../format";
import { useDocumentTitle } from "../hooks";

const diffChip: Record<string, "success" | "danger" | "warning" | "accent"> = {
  added: "success",
  removed: "danger",
  changed: "warning",
  blocks_reordered: "accent",
};

function fmtValue(v: unknown): string {
  if (v === null || v === undefined) return "";
  if (typeof v === "string") return v;
  try {
    return JSON.stringify(v);
  } catch {
    return String(v);
  }
}

function short(s: string, n = 160): string {
  return s.length > n ? s.slice(0, n) + "…" : s;
}

export function PageRevisionsPage() {
  const { id } = useParams();
  const [data, setData] = useState<RevisionListData | null>(null);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffMode, setDiffMode] = useState("");
  const [fromSel, setFromSel] = useState("0");
  const [toSel, setToSel] = useState("0");
  useDocumentTitle("Revisions");

  const load = useCallback(() => {
    setError("");
    setNotice("");
    setDiff(null);
    // Revision ids belong to one page: the pair selectors must not survive a
    // move to another page's history.
    setFromSel("0");
    setToSel("0");
    api
      .get<RevisionListData>(`/pages/${id}/revisions`)
      .then(setData)
      .catch((e) => setError(e instanceof ApiError ? e.message : "Failed to load revisions"));
  }, [id]);

  useEffect(() => {
    load();
  }, [load]);

  const compare = (revId: number) => {
    setBusy(true);
    api
      .get<DiffResult>(`/pages/${id}/revisions/${revId}/compare`)
      .then((d) => {
        setDiff(d);
        setDiffMode(`Revision ${revId} vs the current content`);
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Compare failed"))
      .finally(() => setBusy(false));
  };

  const diffPair = () => {
    const from = Number(fromSel);
    const to = Number(toSel);
    if (!from || !to) return;
    setBusy(true);
    api
      .get<DiffResult>(`/pages/${id}/revisions/diff?from=${from}&to=${to}`)
      .then((d) => {
        setDiff(d);
        setDiffMode(`Revision ${from} → revision ${to}`);
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : "Diff failed"))
      .finally(() => setBusy(false));
  };

  const restore = (revId: number) => {
    setBusy(true);
    return api
      .post<{ message: string }>(`/pages/${id}/revisions/${revId}/restore`)
      .then(() => {
        setNotice(`Revision #${revId} restored and published.`);
        load();
      })
      .catch((e) => {
        throw e instanceof ApiError ? e : new Error("Restore failed");
      })
      .finally(() => setBusy(false));
  };

  const revLabel = (r: { id: number; created_at: string }) => `#${r.id} · ${formatDateTime(parseServerTime(r.created_at))}`;
  const revisions = data?.revisions ?? [];

  return (
    <div>
      <PageHeader
        title="Revisions"
        description="Every save is kept. Compare versions to see what changed, and restore one to bring it back."
        crumbs={[{ label: "Pages", url: "/pages" }, { label: "Revisions" }]}
      >
        <ActionButton to={`/pages/${id}`} variant="outline">
          Back to page
        </ActionButton>
      </PageHeader>

      {error && <ErrorBanner onDismiss={() => setError("")}>{error}</ErrorBanner>}
      {notice && <SuccessBanner>{notice}</SuccessBanner>}
      
      {data && revisions.length === 0 && (
        <EmptyState
          icon={<HistoryIcon className="size-5" />}
          title="No revisions yet"
          description="Revisions appear as soon as this page is saved or published."
          action={
            <ActionButton to={`/pages/${id}`} variant="outline">
              Back to page
            </ActionButton>
          }
        />
      )}

      {data && revisions.length > 0 && (
        <>
          <Card className="mb-5">
            <Card.Header>
              <SectionTitle>Compare two revisions</SectionTitle>
            </Card.Header>
            <Card.Content className="flex flex-wrap items-end gap-3">
              <Select name="from-revision" value={fromSel} placeholder="From revision" onChange={(v) => setFromSel(String(v ?? "0"))}>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="0" textValue="Choose an older revision">
                      — Older revision —
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {revisions.map((r) => (
                      <ListBox.Item key={r.id} id={String(r.id)} textValue={revLabel(r)}>
                        {revLabel(r)}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
              <Select name="to-revision" value={toSel} placeholder="To revision" onChange={(v) => setToSel(String(v ?? "0"))}>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="0" textValue="Choose a newer revision">
                      — Newer revision —
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {revisions.map((r) => (
                      <ListBox.Item key={r.id} id={String(r.id)} textValue={revLabel(r)}>
                        {revLabel(r)}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
              <Button type="button" variant="outline" isDisabled={busy || fromSel === "0" || toSel === "0"} onPress={diffPair}>
                Compare
              </Button>
            </Card.Content>
          </Card>

          <div className="mb-5">
            <TableSurface>
              <Table variant="secondary">
                <Table.ScrollContainer>
                  <Table.Content aria-label="Revisions">
                    <Table.Header>
                      <Table.Column isRowHeader>Revision</Table.Column>
                      <Table.Column style={{ minWidth: "200px" }}>Saved</Table.Column>
                      <Table.Column style={{ minWidth: "160px" }}>Author</Table.Column>
                      <Table.Column>Status</Table.Column>
                      <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {revisions.map((r) => {
                        const isLatest = r.id === data.latest_revision_id;
                        return (
                          <Table.Row key={r.id}>
                            <Table.Cell className="font-medium">
                              <span className="flex items-center gap-2">
                                #{r.id}
                                {isLatest && (
                                  <Chip color="accent" variant="soft">
                                    Latest
                                  </Chip>
                                )}
                              </span>
                            </Table.Cell>
                            <Table.Cell className="text-muted">
                              <span title={r.created_at}>
                                {formatDateTime(parseServerTime(r.created_at))}{" "}
                                <span className="text-xs">({timeAgo(parseServerTime(r.created_at))})</span>
                              </span>
                            </Table.Cell>
                            <Table.Cell className="text-muted">{r.created_by || "—"}</Table.Cell>
                            <Table.Cell>
                              <RevisionStatus status={r.status} />
                            </Table.Cell>
                            <Table.Cell style={{ textAlign: "right" }}>
                              <div className="flex items-center justify-end gap-3">
                                <Button size="sm" type="button" variant="ghost" isDisabled={busy} onPress={() => compare(r.id)}>
                                  Compare with current
                                </Button>
                                {!isLatest && (
                                  <ConfirmAction
                                    title="Restore this revision?"
                                    body={
                                      <>
                                        The page content will be replaced with revision <strong>#{r.id}</strong> and published.
                                      </>
                                    }
                                    label="Restore"
                                    confirmLabel="Restore & publish"
                                    action={() => restore(r.id)}
                                  />
                                )}
                              </div>
                            </Table.Cell>
                          </Table.Row>
                        );
                      })}
                    </Table.Body>
                  </Table.Content>
                </Table.ScrollContainer>
              </Table>
            </TableSurface>
            <MutedText className="mt-3">The latest revision is what the page currently holds.</MutedText>
          </div>

          {diff && (
            <div>
              <SectionTitle>{diffMode}</SectionTitle>
              {diff.fields.length === 0 ? (
                <EmptyState title="No differences" description="The two versions hold the same content." />
              ) : (
                <TableSurface>
                  <Table variant="secondary">
                    <Table.ScrollContainer>
                      <Table.Content aria-label="Diff">
                        <Table.Header>
                          <Table.Column isRowHeader style={{ minWidth: "140px" }}>Field</Table.Column>
                          <Table.Column>Change</Table.Column>
                          <Table.Column style={{ minWidth: "220px" }}>Before</Table.Column>
                          <Table.Column style={{ minWidth: "220px" }}>After</Table.Column>
                        </Table.Header>
                        <Table.Body>
                          {diff.fields.map((f, i) => (
                            <Table.Row key={i}>
                              <Table.Cell className="font-medium">{f.field}</Table.Cell>
                              <Table.Cell>
                                <Chip color={diffChip[f.status] ?? "warning"} variant="soft">
                                  {f.status.replace("_", " ")}
                                </Chip>
                              </Table.Cell>
                              <Table.Cell>
                                <span className="font-mono text-xs text-muted">{short(fmtValue(f.old)) || "—"}</span>
                              </Table.Cell>
                              <Table.Cell>
                                <span className="font-mono text-xs">{short(fmtValue(f.new)) || "—"}</span>
                              </Table.Cell>
                            </Table.Row>
                          ))}
                        </Table.Body>
                      </Table.Content>
                    </Table.ScrollContainer>
                  </Table>
                </TableSurface>
              )}
            </div>
          )}
        </>
      )}
    </div>
  );
}
