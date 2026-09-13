import { useCallback, useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Alert, Button, Card, Chip, ListBox, Select, Table } from "@heroui/react";
import { api, ApiError } from "../api";
import type { DiffResult, RevisionListData } from "../types";
import { ActionButton, ConfirmAction, ErrorBanner, Loading, MutedText, PageHeader, RevisionStatus, SectionTitle, TableSurface } from "../ui";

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

function short(s: string, n = 140): string {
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

  const load = useCallback(() => {
    setError("");
    setNotice("");
    setDiff(null);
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
        setDiffMode(`Revision ${revId} vs current content`);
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
        setNotice("Revision restored and published.");
        load();
      })
      .catch((e) => {
        throw e instanceof ApiError ? e : new Error("Restore failed");
      })
      .finally(() => setBusy(false));
  };

  const revLabel = (r: { id: number; created_at: string }) =>
    `#${r.id} · ${r.created_at.replace("T", " ").slice(0, 19)}`;

  return (
    <div>
      <PageHeader title="Revisions">
        <ActionButton to={`/pages/${id}`} variant="ghost">
          Back to page
        </ActionButton>
      </PageHeader>

      {error && <ErrorBanner>{error}</ErrorBanner>}
      {notice && (
        <Alert status="success" className="mb-4">
          <Alert.Indicator />
          <Alert.Content>
            <Alert.Description>{notice}</Alert.Description>
          </Alert.Content>
        </Alert>
      )}
      {!data && !error && <Loading />}

      {data && (
        <>
          <Card className="mb-4">
            <Card.Content className="flex flex-wrap items-end gap-3">
              <Select name="from-revision" value={fromSel} placeholder="From revision" onChange={(v) => setFromSel(String(v ?? "0"))}>
                <Select.Trigger>
                  <Select.Value />
                  <Select.Indicator />
                </Select.Trigger>
                <Select.Popover>
                  <ListBox>
                    <ListBox.Item id="0" textValue="Choose a from-revision">
                      — Choose revision —
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {data.revisions.map((r) => (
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
                    <ListBox.Item id="0" textValue="Choose a to-revision">
                      — Choose revision —
                      <ListBox.ItemIndicator />
                    </ListBox.Item>
                    {data.revisions.map((r) => (
                      <ListBox.Item key={r.id} id={String(r.id)} textValue={revLabel(r)}>
                        {revLabel(r)}
                        <ListBox.ItemIndicator />
                      </ListBox.Item>
                    ))}
                  </ListBox>
                </Select.Popover>
              </Select>
              <Button type="button" variant="outline" isDisabled={busy || fromSel === "0" || toSel === "0"} onPress={diffPair}>
                Compare pair
              </Button>
            </Card.Content>
          </Card>

          <div className="mb-4">
            <TableSurface>
              <Table variant="secondary">
                <Table.ScrollContainer>
                  <Table.Content aria-label="Revisions">
                    <Table.Header>
                      <Table.Column>Revision</Table.Column>
                      <Table.Column>Date</Table.Column>
                      <Table.Column style={{ minWidth: "180px" }}>Author</Table.Column>
                      <Table.Column>Status</Table.Column>
                      <Table.Column style={{ textAlign: "right" }}>Actions</Table.Column>
                    </Table.Header>
                    <Table.Body>
                      {data.revisions.length === 0 && (
                        <Table.Row>
                          <Table.Cell colSpan={5} className="text-muted">
                            No revisions recorded for this page yet.
                          </Table.Cell>
                        </Table.Row>
                      )}
                      {data.revisions.map((r) => (
                        <Table.Row key={r.id}>
                          <Table.Cell className="font-medium">
                            #{r.id}
                            {r.id === data.latest_revision_id && <span className="ml-2 text-xs text-muted">latest</span>}
                          </Table.Cell>
                          <Table.Cell className="text-muted">{r.created_at.replace("T", " ").slice(0, 19)}</Table.Cell>
                          <Table.Cell className="text-muted">{r.created_by || "—"}</Table.Cell>
                          <Table.Cell>
                            <RevisionStatus status={r.status} />
                          </Table.Cell>
                          <Table.Cell style={{ textAlign: "right" }}>
                            <div className="flex items-center justify-end gap-3">
                              <Button size="sm" type="button" variant="ghost" isDisabled={busy} onPress={() => compare(r.id)}>
                                Compare
                              </Button>
                              <ConfirmAction
                                title="Restore revision"
                                body={`Restore revision #${r.id}? The page will be updated to this version and published.`}
                                label="Restore"
                                action={() => restore(r.id)}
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
          </div>

          {diff && (
            <div>
              <SectionTitle>{diffMode}</SectionTitle>
              {diff.fields.length === 0 ? (
                <MutedText>No differences.</MutedText>
              ) : (
                <TableSurface>
                  <Table variant="secondary">
                    <Table.ScrollContainer>
                      <Table.Content aria-label="Diff">
                        <Table.Header>
                          <Table.Column style={{ minWidth: "140px" }}>Field</Table.Column>
                          <Table.Column>Change</Table.Column>
                          <Table.Column style={{ minWidth: "200px" }}>Old</Table.Column>
                          <Table.Column style={{ minWidth: "200px" }}>New</Table.Column>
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
                              <Table.Cell className="text-muted">{short(fmtValue(f.old)) || <em>—</em>}</Table.Cell>
                              <Table.Cell className="text-muted">{short(fmtValue(f.new)) || <em>—</em>}</Table.Cell>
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
