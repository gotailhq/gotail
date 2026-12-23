import { PERM, useAuth, useCan } from "../auth";
import { StatCard } from "../cards";
import { ExtensionCards, Slot } from "../extensions";
import { formatDateTime, parseServerTime, timeAgo } from "../format";
import { useDocumentTitle, useFailure } from "../hooks";
import { FileIcon, HistoryIcon, ImageIcon, PagesIcon } from "../icons";
import { ListTable } from "../list";
import { useApiQuery } from "../query";
import type { PageRow } from "../types";
import { ActionButton, EmptyState, FailureBanner, LinkButton, PageHeader, PageStatus, SectionTitle } from "../ui";
import { SnippetCards, useCountedSnippets } from "./snippets-index";

// The API leaves out what the account may not see.
type Dash = { live_pages?: number; images?: number; documents?: number; edited?: (PageRow & { edited_by: string; edited_at: string })[] };

export function DashboardPage() {
  const { user } = useAuth();
  const can = useCan();
  useDocumentTitle("Dashboard");
  const { data, error, refetch } = useApiQuery<Dash>("/dashboard", { staleTime: 0 });
  const failure = useFailure(error, "Failed to load the dashboard");
  const { types } = useCountedSnippets(can(PERM.snippetView));
  return (
    <div>
      <PageHeader title="Dashboard" description={user?.first_name ? `Welcome back, ${user.first_name}.` : "Welcome back."} />
      <FailureBanner failure={failure} retry={refetch} />

      {(can(PERM.pageView) || can(PERM.mediaView)) && (
        <div className="mb-8 grid gap-4 sm:grid-cols-3">
          {can(PERM.pageView) && <StatCard label={data?.live_pages === 1 ? "Published page" : "Published pages"} value={data?.live_pages} to="/pages" icon={<PagesIcon className="size-6" />} />}
          {can(PERM.mediaView) && <StatCard label={data?.images === 1 ? "Image" : "Images"} value={data?.images} to="/media" icon={<ImageIcon className="size-6" />} />}
          {can(PERM.mediaView) && <StatCard label={data?.documents === 1 ? "Document" : "Documents"} value={data?.documents} to="/documents" icon={<FileIcon className="size-6" />} />}
        </div>
      )}

      <Slot name="dashboard.afterStats" />
      <ExtensionCards />

      {can(PERM.pageView) && !error && (
        <section className="mb-8">
          <SectionTitle>Recently edited</SectionTitle>
          {data?.edited?.length === 0 ? (
            <EmptyState icon={<HistoryIcon className="size-5" />} title="Nothing has been edited yet" description="The pages that somebody saved last are listed here." action={<ActionButton to="/pages" variant="outline">Go to pages</ActionButton>} />
          ) : (
            <ListTable
              label="Recently edited pages"
              rows={data?.edited}
              error={error}
              id={(p) => p.id}
              columns={[
                {
                  title: "Title",
                  min: 220,
                  cell: (p) => (
                    <LinkButton to={`/pages/${p.id}`} className="font-medium">
                      {p.title || "(untitled)"}
                    </LinkButton>
                  ),
                },
                { title: "Status", cell: (p) => <PageStatus live={p.live} changed={p.has_unpublished_changes} /> },
                { title: "Edited by", min: 140, className: "text-muted", cell: (p) => p.edited_by || "—" },
                {
                  title: "When",
                  min: 130,
                  className: "text-muted",
                  cell: (p) => <span title={formatDateTime(parseServerTime(p.edited_at))}>{timeAgo(parseServerTime(p.edited_at))}</span>,
                },
              ]}
            />
          )}
        </section>
      )}

      {types && types.length > 0 && <SnippetCards title="Snippets" types={types} />}
    </div>
  );
}
