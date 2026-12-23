import { useState } from "react";
import { Button, Chip, ListBox, Select, Switch } from "@heroui/react";
import { download } from "../api";
import { formatDateTime, parseServerTime } from "../format";
import { useDocumentTitle } from "../hooks";
import { DownloadIcon, HistoryIcon } from "../icons";
import { DateRangeControl, type DayRange } from "../lazy-controls";
import { ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { useApiQuery } from "../query";
import { useToast } from "../toast";
import type { AuditRow } from "../types";
import { EmptyState, FailureBanner, MutedText, PageHeader } from "../ui";

const EVERY = "every";

// "page.publish" -> "Page: publish"
function actionLabel(action: string): string {
  const [first, ...rest] = action.replace(/[_-]+/g, " ").split(".");
  return first.charAt(0).toUpperCase() + first.slice(1) + (rest.length ? `: ${rest.join(" ")}` : "");
}

export function AuditLogPage() {
  const [action, setAction] = useState(EVERY);
  const [failedOnly, setFailedOnly] = useState(false);
  const [range, setRange] = useState<DayRange>({});
  const [exporting, setExporting] = useState(false);
  const toast = useToast();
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

  function narrow<T>(set: (value: T) => void) {
    return (value: T) => {
      set(value);
      setPage(1);
    };
  }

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
          <Select.Trigger>
            <Select.Value />
            <Select.Indicator />
          </Select.Trigger>
          <Select.Popover>
            <ListBox>
              {[EVERY, ...actions].map((a) => (
                <ListBox.Item key={a} id={a} textValue={a === EVERY ? "Every action" : actionLabel(a)}>
                  {a === EVERY ? "Every action" : actionLabel(a)}
                  <ListBox.ItemIndicator />
                </ListBox.Item>
              ))}
            </ListBox>
          </Select.Popover>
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
            { title: "When", min: 170, className: "whitespace-nowrap text-muted", cell: (row) => formatDateTime(parseServerTime(row.created_at)) },
            {
              title: "What happened",
              min: 280,
              names: true,
              cell: (row) => (
                <>
                  <span className="flex flex-wrap items-baseline gap-x-2">
                    {row.summary || actionLabel(row.action)}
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
            { title: "Who", min: 180, cell: (row) => row.user || <span className="text-muted">Nobody signed in</span> },
            { title: "From", min: 120, className: "text-muted", cell: (row) => row.ip_address || "—" },
          ]}
        />
      )}
      <ListPager list={list} />
    </div>
  );
}
