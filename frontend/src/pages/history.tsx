import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Button, Checkbox, Chip } from "@heroui/react";
import { api } from "../api";
import { PERM, useCan } from "../auth";
import { ChangesDialog } from "../changes";
import { formatDateTime } from "../format";
import { useDocumentTitle, useIsOpen } from "../hooks";
import { HistoryIcon } from "../icons";
import { ListPager, ListTable, useSearchList } from "../list";
import { fetchApiQuery, forgetApi, invalidateApi } from "../query";
import { ReviewStory } from "../review";
import { sayDone } from "../schedule";
import { toast } from "../toast";
import type { Crumb, Version } from "../types";
import { ButtonLink } from "../buttons";
import { Ago, EmptyState, FailureBanner, MutedText, PageHeader, Part } from "../ui";
import { Tick } from "../form-layout";

type Data = { title: string; crumbs: Crumb[]; published_id?: number; rows: Version[]; total: number; page: number; per_page: number; limit?: number };

type Compared = { from: string; to: number; title: string; restores?: boolean };

const when = (v: Version) => formatDateTime(v.created_at);
const nameOf = (v: Version) => `version #${v.id} of ${when(v)}`; // two of them may be of the same minute

export function PageHistoryPage() {
  const { id } = useParams();
  return <HistoryPage record={`/pages/${id}`} noun="page" list="/pages" />;
}

export function SnippetHistoryPage() {
  const { table, id } = useParams();
  return <HistoryPage record={`/snippets/${table}/${id}`} noun="entry" list="/snippets" />;
}

function HistoryPage({ record, noun, list: stale }: { record: string; noun: "page" | "entry"; list: string }) {
  const list = useSearchList<Data>(`${record}/revisions`, "the history", { staleTime: 0 });
  const { data, failure } = list;
  const can = useCan();
  const mayRestore = can(noun === "page" ? PERM.pageEdit : PERM.snippetEdit);
  const nav = useNavigate();
  const isOpen = useIsOpen();
  const [picked, setPicked] = useState<Version[]>([]);
  const [compared, setCompared] = useState<Compared | null>(null);
  const [busy, setBusy] = useState(false);
  useDocumentTitle(data && `History of ${data.title}`);

  const newest = data?.page === 1 ? data.rows[0]?.id : undefined;
  // The version before is gone at the limit as well, beyond which only the published one is kept.
  const rankOf = (v: Version) => (data ? (data.page - 1) * data.per_page + data.rows.indexOf(v) + 1 : 0);
  const hasBefore = (v: Version) => rankOf(v) !== data?.total && rankOf(v) !== data?.limit;

  async function restore(id: number) {
    setBusy(true);
    failure.clear();
    try {
      const { unscheduled, kept_slug: slug } = await api.post<{ unscheduled?: string; kept_slug?: string }>(`${record}/revisions/${id}/restore`);
      await invalidateApi(stale);
      forgetApi(record); // or its form would begin with what was there before
      // The one that was restored, also when somebody else has edited the page before the button is pressed.
      const version = unscheduled ? fetchApiQuery<{ version: string }>(record).then((page) => page.version) : undefined;
      if (noun === "entry") toast("ok", "Version restored");
      else {
        const news = slug ? `The page keeps the slug “${slug}”, because another page has the old one by now.` : "";
        sayDone("Version restored as the draft", unscheduled, can(PERM.pagePublish) ? { path: record, version: () => version } : undefined, news);
      }
      if (isOpen.current) nav(record);
    } catch (err) {
      failure.show(err, "The version could not be restored");
      setCompared(null);
    } finally {
      setBusy(false);
    }
  }

  function comparePicked() {
    const [older, newer] = [...picked].sort((a, b) => a.id - b.id);
    setCompared({ from: String(older.id), to: newer.id, title: `From ${when(older)} to ${when(newer)}` });
  }

  return (
    <div>
      <PageHeader
        title="History"
        description={data && `${data.limit ? `The last ${data.limit} saves of “${data.title}” are` : `Every save of “${data.title}” is`} kept. See what a save changed, or bring a version back.`}
        crumbs={[...(data?.crumbs ?? []), { label: "History" }]}
      >
        <ButtonLink to={record} variant="outline">
          {`Back to the ${noun}`}
        </ButtonLink>
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />

      {data?.total === 0 ? (
        <EmptyState icon={<HistoryIcon className="size-5" />} title="No versions yet" description={`The first one is kept when somebody saves this ${noun}.`} />
      ) : (
        <>
          {noun === "page" && <ReviewStory pageId={record.replace("/pages/", "")} />}
          <div className="mb-3 flex min-h-9 flex-wrap items-center gap-2 text-sm">
            <div role="status">
              {picked.length === 0 ? <MutedText>Tick two versions to compare them.</MutedText> : <span className="font-medium">{picked.length === 1 ? "1 version ticked" : "2 versions ticked"}</span>}
            </div>
            {picked.length > 0 && (
              <Part label="Ticked versions" className="contents">
                <Button size="sm" isDisabled={picked.length < 2} onPress={comparePicked}>
                  Compare
                </Button>
                <Button size="sm" variant="ghost" onPress={() => setPicked([])}>
                  Clear
                </Button>
              </Part>
            )}
          </div>
          <ListTable
            label="Versions"
            rows={data?.rows}
            error={list.error}
            id={(v) => v.id}
            columns={[
              {
                title: <span className="sr-only">Compare</span>,
                leads: true,
                cell: (v) => {
                  const isPicked = picked.some((p) => p.id === v.id);
                  return (
                    <Checkbox
                      aria-label={`Compare ${nameOf(v)}`}
                      isSelected={isPicked}
                      isDisabled={!isPicked && picked.length === 2}
                      onChange={(on) => setPicked(on ? [...picked, v] : picked.filter((p) => p.id !== v.id))}
                    >
                      <Tick />
                    </Checkbox>
                  );
                },
              },
              {
                title: "Version",
                names: true,
                cell: (v) => (
                  <>
                    <span className="flex flex-wrap items-center gap-x-2 font-medium">
                      {when(v)}
                      {v.id === newest && <Chip color="accent" variant="soft">Current</Chip>}
                    </span>
                    <MutedText className="block text-xs">
                      {`#${v.id} · ${v.comment || "Saved"} · `}
                      <Ago at={v.created_at} />
                    </MutedText>
                  </>
                ),
              },
              { title: "Saved by", className: "text-muted", cell: (v) => v.created_by },
              {
                title: "On the site",
                className: "text-muted",
                cell: (v) => (v.id === data?.published_id ? <Chip color="success" variant="soft">Published</Chip> : v.status === "published" ? "Earlier" : ""),
              },
            ]}
            hasWideActions
            actions={(v) => (
              <>
                {hasBefore(v) && (
                  <Button size="sm" variant="ghost" aria-label={`Changes: ${nameOf(v)}`} onPress={() => setCompared({ from: "previous", to: v.id, title: `What changed on ${when(v)}` })}>
                    Changes
                  </Button>
                )}
                {v.id !== newest && (
                  <Button size="sm" variant="ghost" aria-label={`${mayRestore ? "Restore" : "Compare with current"}: ${nameOf(v)}`} onPress={() => setCompared({ from: "current", to: v.id, title: mayRestore ? `Restore the version of ${when(v)}?` : `The current version, compared with ${when(v)}`, restores: mayRestore })}>
                    {mayRestore ? "Restore" : "Compare with current"}
                  </Button>
                )}
              </>
            )}
          />
          <ListPager list={list} />
        </>
      )}

      {compared && (
        <ChangesDialog
          path={`${record}/revisions/diff?from=${compared.from}&to=${compared.to}`}
          title={compared.title}
          note={
            compared.restores &&
            (noun === "page" ? "It becomes the draft of this page. Visitors see it once the page is published. This is what changes in the draft:" : "It shows at once wherever the entry is used. This is what changes:")
          }
          same={compared.from === "current" ? `This is what the ${noun} holds now.` : "The two versions are the same."}
          onClose={() => setCompared(null)}
          actions={
            compared.restores
              ? (changes) => (
                  <Button isPending={busy} isDisabled={!changes?.length} onPress={() => void restore(compared.to)}>
                    Restore this version
                  </Button>
                )
              : undefined
          }
        />
      )}
    </div>
  );
}
