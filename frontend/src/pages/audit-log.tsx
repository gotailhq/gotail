import { startTransition, useState } from "react";
import { Button, Chip, Select, Switch } from "@heroui/react";
import { download } from "../api";
import type { DayRange } from "../dayrange";
import { formatDateTime } from "../format";
import { useDocumentTitle } from "../hooks";
import { DownloadIcon, HistoryIcon } from "../icons";
import { DateRangeControl } from "../lazy-controls";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { useApiQuery } from "../query";
import { toast } from "../toast";
import type { AuditRow } from "../types";
import { EmptyState, FailureBanner, MutedText, PageHeader } from "../ui";
import { SelectList } from "../form-layout";

const EVERY = "every";

// "page.publish" -> "Page: publish"
function actionLabel(action: string): string {
  const [first, ...rest] = action.replace(/[_-]+/g, " ").split(".");
  return first.charAt(0).toUpperCase() + first.slice(1) + (rest.length ? `: ${rest.join(" ")}` : "");
}

// A time in the sentence of an entry is in UTC, and here it is that of whoever reads it.
const inOwnTime = (summary: string) => summary.replace(/\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ/g, formatDateTime);

export function AuditLogPage() {
  const [action, setAction] = useState(EVERY);
  const [failedOnly, setFailedOnly] = useState(false);
  const [range, setRange] = useState<DayRange>({});
  const [exporting, setExporting] = useState(false);
  useDocumentTitle("Audit log");

  const filters = {
    ...(action !== EVERY && { action }),
    ...(failedOnly && { failed: "1" }),
    ...(range.start && { from: range.start }),
    ...(range.end && { to: range.end }),
  };
  const list = useSearchList<{ rows: AuditRow[]; total: number }>("/audit", "the audit log", { filters, staleTime: 0 });
  const { data, failure, q, setPage } = list;
  const actions = useApiQuery<{ actions: string[] }>("/audit/actions").data?.actions ?? [];
  const filtered = !!q || Object.keys(filters).length > 0;

  const narrow = <T,>(set: (value: T) => void) => (value: T) =>
    startTransition(() => {
      set(value);
      setPage(1);
    });

  // The file holds what the filters let through, and not only this page.
  async function exportCSV() {
    setExporting(true);
    failure.clear();
    try {
      await download(`/audit/export.csv?${new URLSearchParams({ q, ...filters })}`);
      toast("ok", "Audit log downloaded");
    } catch (e) {
      failure.show(e, "Could not download the audit log");
    } finally {
      setExporting(false);
    }
  }

  return (
    <div>
      <PageHeader
        title="Audit log"
        description="Who changed what in the admin, and when. Refused attempts are kept too."
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Audit log" }]}
      >
        <Button size="sm" variant="outline" isPending={exporting} onPress={() => void exportCSV()}>
          <DownloadIcon className="size-4" />
          Download CSV
        </Button>
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />

      <ListSearch list={list} placeholder="Search by action, object, address or person" noun="entry" nouns="entries">
        <DateRangeControl value={range} onChange={narrow(setRange)} />
        <Select aria-label="Action" className="w-52" value={action} onChange={(v) => narrow(setAction)(String(v ?? EVERY))}>
          <SelectList options={[{ value: EVERY, label: "Every action" }, ...actions.map((a) => ({ value: a, label: actionLabel(a) }))]} />
        </Select>
        <Switch isSelected={failedOnly} onChange={narrow(setFailedOnly)}>
          <Switch.Content>
            <Switch.Control>
              <Switch.Thumb />
            </Switch.Control>
            Only what failed
          </Switch.Content>
        </Switch>
      </ListSearch>

      {data && data.total === 0 && !filtered ? (
        <EmptyState icon={<HistoryIcon className="size-5" />} title="Nothing recorded yet" description="The log starts with the first change or sign-in." />
      ) : (
        <ListTable
          label="Audit log"
          rows={data?.rows}
          error={list.error}
          id={(row) => row.id}
          nothing="Nothing matches these filters."
          columns={[
            { title: "When", className: "whitespace-nowrap text-muted", cell: (row) => formatDateTime(row.created_at) },
            {
              title: "What happened",
              names: true,
              cell: (row) => (
                <>
                  <span className="flex flex-wrap items-baseline gap-x-2">
                    {row.summary ? inOwnTime(row.summary) : actionLabel(row.action)}
                    {row.failed && (
                      <Chip color="danger" variant="soft">
                        {row.status === 403 ? "Refused" : "Failed"}
                      </Chip>
                    )}
                  </span>
                  <MutedText className="block text-xs">
                    {[row.summary && actionLabel(row.action), row.object_id && `${row.object_type} #${row.object_id}`].filter(Boolean).join(" · ")}
                  </MutedText>
                </>
              ),
            },
            { title: "Who", cell: (row) => row.user || <span className="text-muted">Nobody signed in</span> },
            { title: "From", className: "text-muted", cell: (row) => row.ip_address },
          ]}
        />
      )}
      <ListPager list={list} />
    </div>
  );
}
