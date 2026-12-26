import { Chip } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { CHOOSER_PER_PAGE } from "../blocks/chooserdata";
import { RowActions } from "../action-buttons";
import { useDocumentTitle, useFailure } from "../hooks";
import { useListSearch } from "../list-address";
import { LinkIcon, PlusIcon } from "../icons";
import { EditLink, ListPager, ListSearch, ListTable } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { toast } from "../toast";
import { ButtonLink, TextLink } from "../buttons";
import { DeleteAction } from "../confirm";
import { EmptyState, FailureBanner, MutedText, PageHeader } from "../ui";

// One row of the list (Go: redirectRow in internal/admin/api_redirects.go).
export type RedirectRow = {
  id: number;
  old_path: string;
  to_kind: "page" | "url";
  // The destination page's title, or the URL.
  to: string;
  to_url?: string;
  page_id: number | null;
  url: string;
  temporary: boolean;
  site_id: number;
  hostname?: string;
  created_at: string;
  // The destination page was deleted or unpublished, so the redirect serves nobody.
  broken?: boolean;
};

export function RedirectsPage() {
  useDocumentTitle("Redirects");
  const { data, error, refetch } = useApiQuery<{ redirects: RedirectRow[] }>("/redirects");
  const failure = useFailure(error, "Failed to load redirects");
  const search = useListSearch();

  async function remove(redirect: RedirectRow) {
    await api.del(`/redirects/${redirect.id}`);
    toast("ok", "Redirect deleted");
    await invalidateApi("/redirects");
  }

  const all = data?.redirects ?? [];
  // The same path on two hosts is two redirects, so name the site when there are several.
  const showSite = new Set(all.map((r) => r.hostname ?? "")).size > 1;
  const { q, page } = search;
  const found = all.filter((r) => [r.old_path, r.to, r.to_url, r.hostname].some((t) => t?.toLowerCase().includes(q.toLowerCase())));
  const list = { ...search, total: data && found.length };

  const newRedirect = (
    <Allowed perm={PERM.settingsEdit}>
      <ButtonLink to="/settings/redirects/new" icon={<PlusIcon className="size-4" />}>
        New redirect
      </ButtonLink>
    </Allowed>
  );
  return (
    <div>
      <PageHeader
        title="Redirects"
        description="Send visitors of an old address to where the content is now."
        crumbs={[{ label: "Settings", url: "/settings" }, { label: "Redirects" }]}
      >
        {newRedirect}
      </PageHeader>
      <FailureBanner failure={failure} retry={refetch} />
      {data && all.length === 0 ? (
        <EmptyState
          icon={<LinkIcon className="size-5" />}
          title="No redirects yet"
          description="Add one when an address that used to work should still lead somewhere."
          action={newRedirect}
        />
      ) : (
        <>
          <ListSearch list={list} placeholder="Search by path or destination" noun="redirect" />
          <ListTable
            label="Redirects"
            rows={data && found.slice((page - 1) * CHOOSER_PER_PAGE, page * CHOOSER_PER_PAGE)}
            error={error}
            id={(r) => r.id}
            nothing={q ? `No redirect matches “${q}”.` : undefined}
            columns={[
              {
                title: "Old path",
                cell: (r) => (
                  <>
                    <TextLink to={`/settings/redirects/${r.id}`} className="font-mono break-all">
                      {r.old_path}
                    </TextLink>
                    {showSite && <MutedText className="block text-xs">{r.hostname || "A site that no longer exists"}</MutedText>}
                  </>
                ),
              },
              {
                title: "Leads to",
                cell: (r) => (
                  <>
                    <span className={r.to_kind === "page" ? "" : "font-mono break-all"}>{r.to}</span>
                    {r.broken ? (
                      <span className="block text-xs text-danger-soft-foreground">This page is not published, so the redirect leads nowhere.</span>
                    ) : (
                      r.to_url && <MutedText className="block font-mono text-xs">{r.to_url}</MutedText>
                    )}
                  </>
                ),
              },
              {
                title: "Kind",
                cell: (r) => (
                  <Chip color={r.temporary ? "warning" : "default"} variant="soft">
                    {r.temporary ? "Temporary" : "Permanent"}
                  </Chip>
                ),
              },
            ]}
            actions={(r) => (
              <>
                <RowActions resource="redirects" target={{ id: r.id, label: r.old_path, type: r.to_kind }} />
                <EditLink to={`/settings/redirects/${r.id}`} name={r.old_path} perm={PERM.settingsEdit} />
                <Allowed perm={PERM.settingsEdit}>
                  <DeleteAction
                    of={r.old_path}
                    title="Delete this redirect?"
                    body={
                      <>
                        Visitors of <strong className="font-mono">{r.old_path}</strong> will get the not-found page.
                      </>
                    }
                    action={() => remove(r)}
                  />
                </Allowed>
              </>
            )}
          />
          <ListPager list={list} />
          <MutedText className="mt-3">A published page at the old path wins over its redirect.</MutedText>
        </>
      )}
    </div>
  );
}
