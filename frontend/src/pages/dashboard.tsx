import { PERM, useAuth, useCan } from "../auth";
import { StatCard, typeIcon } from "../cards";
import { ExtensionCards, Slot } from "../extension-hosts";
import { formatDateTime } from "../format";
import { useDocumentTitle, useFailure } from "../hooks";
import { FileIcon, HistoryIcon, ImageIcon, PagesIcon, SnippetIcon } from "../icons";
import { ListTable } from "../list";
import { useApiQuery } from "../query";
import { useReviews } from "../review";
import { useDue } from "../schedule";
import type { PageRow, Review, Schedule, TypeEntry } from "../types";
import { ButtonLink, TextLink } from "../buttons";
import { EmptyState, FailureBanner, MutedText, notLive, PageHeader, PageStatus, SectionTitle, When } from "../ui";
import { UpdateNote, type Update } from "../update-note";

type Edit = { edited_by: string; edited_at: string };
type EditedEntry = Edit & { title: string; url: string; type_label: string };

// The API leaves out what the account may not see. Entries take the place of pages where there are none.
type Dash = { live_pages?: number; images?: number; documents?: number; edited?: (PageRow & Edit)[]; scheduled?: PageRow[]; edited_entries?: EditedEntry[]; update?: Update };

const lastEdit = [
  { title: "Edited by", className: "text-muted", cell: (row: Edit) => row.edited_by },
  { title: "When", className: "text-muted", cell: (row: Edit) => <When at={row.edited_at} /> },
];

export function DashboardPage() {
  const { user, hasPages } = useAuth();
  const can = useCan();
  useDocumentTitle("Dashboard");
  const counted = !hasPages && can(PERM.snippetView);
  const types = useApiQuery<{ types: TypeEntry[] }>("/snippet-types?counts=true", { enabled: counted, staleTime: 0 }).data?.types.filter((t) => t.direct) ?? [];
  const { data, error, refetch } = useApiQuery<Dash>("/dashboard", { staleTime: 0 });
  const failure = useFailure(error, "Failed to load the dashboard");
  const reviews = useReviews();
  useDue([...(data?.scheduled ?? []), ...(data?.edited ?? [])], refetch);
  return (
    <div>
      <PageHeader title="Dashboard" description={user?.first_name ? `Welcome back, ${user.first_name}.` : "Welcome back."}>
        {data?.update && <UpdateNote {...data.update} />}
      </PageHeader>
      <FailureBanner failure={failure} retry={refetch} />

      {(can(PERM.pageView) || can(PERM.mediaView) || types.length > 0) && (
        <div className="mb-8 grid gap-4 sm:grid-cols-3">
          {types.map((t) => (
            <StatCard key={t.table} label={t.display_name} value={t.count} to={`/snippets/${t.table}`} icon={typeIcon(t.icon, <SnippetIcon className="size-6" />, "size-6")} />
          ))}
          {can(PERM.pageView) && <StatCard label={data?.live_pages === 1 ? "Published page" : "Published pages"} value={data?.live_pages} to="/pages" icon={<PagesIcon className="size-6" />} />}
          {can(PERM.mediaView) && <StatCard label={data?.images === 1 ? "Image" : "Images"} value={data?.images} to="/media" icon={<ImageIcon className="size-6" />} />}
          {can(PERM.mediaView) && <StatCard label={data?.documents === 1 ? "Document" : "Documents"} value={data?.documents} to="/documents" icon={<FileIcon className="size-6" />} />}
        </div>
      )}

      {reviews?.waiting.length ? (
        <ReviewList title="Waiting for review" rows={reviews.waiting} who="Asked by" by={(r) => r.submitted_by} words={(r) => r.note} at={(r) => r.submitted_at} open="Review" />
      ) : null}
      {reviews?.sent_back.length ? (
        <ReviewList title="Sent back to you" rows={reviews.sent_back} who="Sent back by" by={(r) => r.decided_by} words={(r) => r.comment} at={(r) => r.decided_at} open="Open" />
      ) : null}

      {data?.scheduled?.length ? (
        <section className="mb-8">
          <SectionTitle>Goes live next</SectionTitle>
          <ListTable
            label="Goes live next"
            rows={data.scheduled}
            error={null}
            id={(p) => p.id}
            columns={[
              { title: "Title", cell: placed },
              { title: "Set by", className: "text-muted", cell: (p) => p.schedule?.set_by },
              { title: "Goes live", cell: ({ schedule }) => schedule && <GoesLive {...schedule} /> },
            ]}
          />
        </section>
      ) : null}

      <Slot name="dashboard.afterStats" />
      <ExtensionCards />

      {can(PERM.pageView) && !error && (
        <section className="mb-8">
          <SectionTitle>Recently edited</SectionTitle>
          {data?.edited?.length === 0 ? (
            <EmptyState icon={<HistoryIcon className="size-5" />} title="Nothing has been edited yet" description="The pages that somebody saved last are listed here." action={<ButtonLink to="/pages" variant="outline">Go to pages</ButtonLink>} />
          ) : (
            <ListTable
              label="Recently edited pages"
              rows={data?.edited}
              error={error}
              id={(p) => p.id}
              columns={[
                { title: "Title", cell: placed },
                { title: "Status", cell: (p) => <PageStatus live={p.live} changed={p.has_unpublished_changes} review={p.review} schedule={p.schedule} /> },
                ...lastEdit,
              ]}
            />
          )}
        </section>
      )}
      {!!data?.edited_entries?.length && (
        <section className="mb-8">
          <SectionTitle>Recently edited</SectionTitle>
          <ListTable
            label="Recently edited entries"
            rows={data.edited_entries}
            error={null}
            id={(e) => e.url}
            columns={[
              {
                title: "Name",
                cell: (e) => (
                  <TextLink to={e.url} className="font-medium">
                    {e.title || "(untitled)"}
                  </TextLink>
                ),
              },
              { title: "Kind", className: "text-muted", cell: (e) => e.type_label },
              ...lastEdit,
            ]}
          />
        </section>
      )}
    </div>
  );
}

const GoesLive = ({ at, failure }: Schedule) => (
  <>
    {failure ? <span className="text-danger-soft-foreground">{notLive(at)}</span> : <When at={at} isPlanned />}
    <span className="mt-0.5 block max-w-md text-xs text-muted">{failure || formatDateTime(at)}</span>
  </>
);

const placed = (p: PageRow) => (
  <>
    <TextLink to={`/pages/${p.id}`} className="font-medium">
      {p.title || "(untitled)"}
    </TextLink>
    {p.location && <MutedText className="block text-xs">{p.location}</MutedText>}
  </>
);

function ReviewList({ title, rows, who, by, words, at, open }: {
  title: string;
  rows: (PageRow & { request: Review })[];
  who: string;
  by: (r: Review) => string | undefined;
  words: (r: Review) => string | undefined;
  at: (r: Review) => string | undefined;
  open: string;
}) {
  return (
    <section className="mb-8">
      <SectionTitle>{title}</SectionTitle>
      <ListTable
        label={title}
        rows={rows}
        error={null}
        id={(p) => p.id}
        columns={[
          { title: "Title", cell: placed },
          { title: who, className: "text-muted", cell: (p) => by(p.request) },
          { title: "Note", className: "text-muted", cell: (p) => words(p.request) && <span className="line-clamp-2 break-words">{words(p.request)}</span> },
          { title: "When", className: "whitespace-nowrap text-muted", cell: (p) => <When at={at(p.request)} /> },
        ]}
        actions={(p) => (
          <ButtonLink to={`/pages/${p.id}`} variant="outline">
            {open}
          </ButtonLink>
        )}
      />
    </section>
  );
}
