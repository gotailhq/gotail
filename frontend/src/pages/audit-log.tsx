import { useEffect, useMemo, useState } from "react";
import { Button, Chip, Table } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { ApiError, download } from "../api";
import { useApiQuery } from "../query";
import type { AuditRow } from "../types";
import {
  EmptyState,
  ErrorBanner,
  MutedText,
  PageHeader,
  Pager,
  SearchInput,
  TableSurface,
} from "../ui";
import { HistoryIcon, UploadIcon } from "../icons";
import { DateRangeControl, type DayRange } from "../lazy-controls";
import { useDocumentTitle } from "../hooks";
import { useToast } from "../toast";
import { formatDateTime, parseServerTime } from "../format";

type ListData = { rows: AuditRow[]; total: number; page: number; per_page: number; search_help?: string };

// The row's own sentence, when a handler supplied one; otherwise the action key
// itself, which already says what happened.
//
// The key is shown the way it is stored — "group.delete", not "Group delete":
// it is what the API records, what the action filter lists, what a search will
// find, and what an export contains, so the screen and the log agree letter for
// letter. The raw details stay available on hover.
function detailText(row: AuditRow): string {
  return row.summary || row.action;
}

const PER_PAGE = 25;

// The audit log: everything that changed in the admin, newest first. Read-only,
// and only reachable with audit:view (the API refuses it otherwise).
export function AuditLogPage() {
  const [query, setQuery] = useState("");
  const [action, setAction] = useState("");
  const [failedOnly, setFailedOnly] = useState(false);
  // The date range is empty by default: with entries purged after a while, the
  // list is short enough to read whole, and a hidden default range would make it
  // look like older actions were missing. Quick-range buttons fill it in.
  const [range, setRange] = useState<DayRange>({});
  const [customOpen, setCustomOpen] = useState(false);
  const [page, setPage] = useState(1);
  const [exporting, setExporting] = useState(false);
  // The download is a write of sorts — it leaves through api, not the cache —
  // so its own failure is reported beside the list's.
  const [exportError, setExportError] = useState("");
  const [dismissed, setDismissed] = useState("");
  const toast = useToast();
  useDocumentTitle("Audit log");

  // The filters the list is showing, as a query string. The export uses the same
  // one, so downloading always matches what is on screen.
  const filterParams = useMemo(() => {
    const params = new URLSearchParams();
    if (query.trim()) params.set("q", query.trim());
    if (action) params.set("action", action);
    if (failedOnly) params.set("failed", "1");
    if (range.start) params.set("from", range.start);
    if (range.end) params.set("to", range.end);
    return params;
  }, [query, action, failedOnly, range]);

  // One page of the log: the filters and the page number are in the path, so
  // each distinct URL is its own cached answer (see query.tsx) and going back to
  // a page already read paints it from the cache. The previous page stays on
  // screen while the next one arrives, so paging does not flash an empty table.
  const listParams = new URLSearchParams(filterParams);
  listParams.set("page", String(page));
  listParams.set("per_page", String(PER_PAGE));
  const { data, error: loadError, refetch } = useApiQuery<ListData>(`/audit?${listParams.toString()}`, {
    placeholderData: keepPreviousData,
  });
  // A load error the editor dismissed stays dismissed until it changes. A
  // download failure is the more recent event and is shown ahead of it.
  const failed = loadError ? (loadError instanceof ApiError ? loadError.message : "Failed to load the audit log") : "";
  const message = exportError || (failed === dismissed ? "" : failed);

  // The action filter's own list of choices. It is the whole set of recorded
  // actions and does not depend on the page below, so it is fetched once.
  const { data: actionData } = useApiQuery<{ actions: string[] }>("/audit/actions");
  const actions = actionData?.actions ?? [];

  // Debounced so typing in the search box does not fire a request per keystroke:
  // the tick the timer leaves behind is what re-asks for the current path, and
  // the effect's own dependencies are the filters that path is built from.
  useEffect(() => {
    const t = window.setTimeout(() => void refetch(), query ? 250 : 0);
    return () => window.clearTimeout(t);
  }, [filterParams, page, refetch]);

  async function exportCSV() {
    if (exporting) return;
    setExporting(true);
    setExportError("");
    try {
      const params = new URLSearchParams(filterParams);
      await download(`/audit/export.csv?${params.toString()}`);
      toast("ok", "Audit log downloaded");
    } catch (e) {
      setExportError(e instanceof ApiError ? e.message : "Could not download the audit log");
    } finally {
      setExporting(false);
    }
  }

  const rows = data?.rows ?? [];
  const totalPages = useMemo(() => (data ? Math.ceil(data.total / PER_PAGE) : 0), [data]);
  const filtered = !!query.trim() || !!action || failedOnly || !!range.start || !!range.end;

  return (
    <div>
      <PageHeader
        title="Audit log"
        description={
          data
            ? `${data.total} recorded ${data.total === 1 ? "action" : "actions"}. Every change in the admin is kept here: content, accounts, groups and settings.`
            : "Everything that changed in the admin, and who changed it."
        }
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Audit log" }]}
      >
        <Button size="sm" variant="outline" isPending={exporting} onPress={() => void exportCSV()}>
          <UploadIcon className="size-4" />
          Download CSV
        </Button>
      </PageHeader>

      {message && (
        <ErrorBanner
          onDismiss={() => {
            setExportError("");
            setDismissed(failed);
          }}
        >
          {message}
          <button type="button" onClick={() => void refetch()} className="ml-2 cursor-pointer underline">
            Retry
          </button>
        </ErrorBanner>
      )}

      <div className="mb-4 flex flex-wrap items-center gap-3">
        <div className="min-w-[220px] flex-1">
          <SearchInput
            value={query}
            onChange={(v) => {
              setQuery(v);
              setPage(1);
            }}
            placeholder={`Search the log (${data?.search_help ?? "action, object, address or who did it"})`}
          />
        </div>
        <div className="flex flex-wrap items-center gap-3">
          <DateRangeControl
            value={range}
            onChange={(r) => {
              setRange(r);
              setPage(1);
            }}
            onClear={() => {
              setRange({});
              setPage(1);
            }}
          />
        </div>
        <label className="flex items-center gap-2 text-sm text-muted">
          <select
            className="rounded-lg border border-border bg-surface px-2 py-1.5 text-sm"
            value={action}
            aria-label="Filter by action"
            onChange={(e) => {
              setAction(e.target.value);
              setPage(1);
            }}
          >
            <option value="">Every action</option>
            {actions.map((a) => (
              <option key={a} value={a}>
                {a}
              </option>
            ))}
          </select>
        </label>
        <label className="flex cursor-pointer items-center gap-2 text-sm text-muted">
          <input
            type="checkbox"
            className="size-4"
            checked={failedOnly}
            onChange={(e) => {
              setFailedOnly(e.target.checked);
              setPage(1);
            }}
          />
          Refused attempts only
        </label>
        {filtered && (
          <button
            type="button"
            className="ml-auto cursor-pointer text-xs text-muted underline"
            onClick={() => {
              setQuery("");
              setAction("");
              setFailedOnly(false);
              setRange({});
              setPage(1);
            }}
          >
            Clear all filters
          </button>
        )}
      </div>

      {data && rows.length === 0 && (
        <EmptyState
          icon={<HistoryIcon className="size-5" />}
          title={filtered ? "Nothing matches those filters" : "Nothing recorded yet"}
          description={
            filtered
              ? "Try a different action, or clear the search."
              : "Actions appear here as soon as someone edits content, changes an account or signs in."
          }
        />
      )}

      {data && rows.length > 0 && (
        <>
          <TableSurface>
            <Table variant="secondary">
              <Table.ScrollContainer>
                <Table.Content aria-label="Audit log">
                  <Table.Header>
                    <Table.Column isRowHeader style={{ minWidth: "170px" }}>When</Table.Column>
                    <Table.Column style={{ minWidth: "180px" }}>Who</Table.Column>
                    <Table.Column style={{ minWidth: "150px" }}>Action</Table.Column>
                    <Table.Column style={{ minWidth: "260px" }}>What happened</Table.Column>
                    <Table.Column style={{ minWidth: "120px" }}>Result</Table.Column>
                    <Table.Column style={{ minWidth: "120px" }}>From</Table.Column>
                  </Table.Header>
                  <Table.Body>
                    {rows.map((row) => (
                      <Table.Row key={row.id}>
                        <Table.Cell className="whitespace-nowrap text-muted">
                          <span title={formatDateTime(parseServerTime(row.created_at))}>
                            {formatDateTime(parseServerTime(row.created_at))}
                          </span>
                        </Table.Cell>
                        <Table.Cell>
                          {row.user ? (
                            <span className="text-sm">{row.user}</span>
                          ) : (
                            <span className="text-sm text-muted" title="Nobody was signed in">
                              —
                            </span>
                          )}
                        </Table.Cell>
                        <Table.Cell className="font-mono text-xs text-muted">{row.action}</Table.Cell>
                        <Table.Cell>
                          <span className="text-sm" title={row.details || undefined}>
                            {detailText(row)}
                          </span>
                          {row.object_type && (
                            <MutedText className="mt-0.5 block text-xs">
                              {row.object_type}
                              {row.object_id ? ` #${row.object_id}` : ""}
                            </MutedText>
                          )}
                        </Table.Cell>
                        <Table.Cell>
                          {row.failed ? (
                            <Chip color="danger" variant="soft">
                              {row.status === 403 ? "Refused" : `Failed (${row.status})`}
                            </Chip>
                          ) : (
                            <Chip color="success" variant="soft">
                              Done
                            </Chip>
                          )}
                        </Table.Cell>
                        <Table.Cell className="font-mono text-xs text-muted">{row.ip_address || "—"}</Table.Cell>
                      </Table.Row>
                    ))}
                  </Table.Body>
                </Table.Content>
              </Table.ScrollContainer>
            </Table>
          </TableSurface>

          <Pager page={page} totalPages={totalPages} onPage={setPage} />

          <MutedText className="mt-3">
            The log is read-only. Refused attempts are kept too, so you can see who tried something their group does not
            allow. Passwords are never written to it. "Download CSV" exports exactly what the filters above are showing.
          </MutedText>
        </>
      )}
    </div>
  );
}
