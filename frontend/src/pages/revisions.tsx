import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Button, Card, Chip, ListBox, Select, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import { fetchApiQuery, invalidateApi, useApiQuery } from "../query";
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

// The history screen, for pages and snippets alike: the API is the same four
// calls under a different base path, and the only wording that changes is the
// noun, plus what restoring means: a page gets a draft, a snippet is live at once.
export function PageRevisionsPage() {
  return <RevisionsPage kind="page" />;
}

export function SnippetRevisionsPage() {
  return <RevisionsPage kind="snippet" />;
}

function RevisionsPage({ kind }: { kind: "page" | "snippet" }) {
  const { id, table } = useParams();
  const isSnippet = kind === "snippet";
  const base = isSnippet ? `/snippets/${table}/${id}/revisions` : `/pages/${id}/revisions`;
  const backTo = isSnippet ? `/snippets/${table}/${id}` : `/pages/${id}`;
  const noun = isSnippet ? "snippet" : "page";
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const [busy, setBusy] = useState(false);
  const [diff, setDiff] = useState<DiffResult | null>(null);
  const [diffMode, setDiffMode] = useState("");
  const [fromSel, setFromSel] = useState("0");
  const [toSel, setToSel] = useState("0");
  // A load error the editor dismissed stays dismissed until it changes.
  const [dismissed, setDismissed] = useState("");
  useDocumentTitle("Revisions");

  // One object's history is one cached answer keyed by its path (see query.tsx):
  // another page's or snippet's history is another query, and this one is still
  // there when the editor comes back to it.
  const { data, error: loadError, refetch } = useApiQuery<RevisionListData>(base);
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load revisions") : error;
  // A failed load, a failed compare and a failed restore all speak through the
  // one banner.
  const message = failed === dismissed ? "" : failed;

  // Another record's history is another query, but the diff panel and the
  // chosen revision pair are local state: they belong to the history they were
  // made for, so switching records (history back/forward between two pages)
  // clears them rather than leaving one page's comparison under another's list.
  useEffect(() => {
    setDiff(null);
    setDiffMode("");
    setNotice("");
    setError("");
    setFromSel("0");
    setToSel("0");
  }, [base]);

  const compare = (revId: number) => {
    setBusy(true);
    fetchApiQuery<DiffResult>(`${base}/${revId}/compare`)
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
    fetchApiQuery<DiffResult>(`${base}/diff?from=${from}&to=${to}`)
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
      .post<{ message: string }>(`${base}/${revId}/restore`)
      .then(async () => {
        setNotice(isSnippet ? `Revision #${revId} restored.` : `Revision #${revId} is now the page's draft. Publish the page to put it on the site.`);
        // The restored content is what the object and every listing of it now
        // holds.
        await invalidateApi(isSnippet ? "/snippets" : "/pages");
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
        crumbs={[{ label: isSnippet ? "Snippets" : "Pages", url: isSnippet ? "/snippets" : "/pages" }, { label: "Revisions" }]}
      >
        <ActionButton to={backTo} variant="outline">
          {`Back to ${noun}`}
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
      {notice && <SuccessBanner>{notice}</SuccessBanner>}
      
      {data && revisions.length === 0 && (
        <EmptyState
          icon={<HistoryIcon className="size-5" />}
          title="No revisions yet"
          description={isSnippet ? "Revisions appear as soon as this snippet is saved." : "Revisions appear as soon as this page is saved or published."}
          action={
            <ActionButton to={backTo} variant="outline">
              {`Back to ${noun}`}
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
                                        {isSnippet ? (<>The snippet will be replaced with revision <strong>#{r.id}</strong>. Every page using it shows the new content immediately.</>) : (<>Revision <strong>#{r.id}</strong> becomes the page's draft. Visitors see it once the page is published.</>)}
                                      </>
                                    }
                                    label="Restore"
                                    confirmLabel="Restore"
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
            <MutedText className="mt-3">{`The latest revision is what the ${noun} currently holds.`}</MutedText>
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
