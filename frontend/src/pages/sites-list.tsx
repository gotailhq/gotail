import { Chip } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { RowActions } from "../action-buttons";
import { useDocumentTitle, useFailure } from "../hooks";
import { GlobeIcon, PlusIcon } from "../icons";
import { EditLink, ListTable } from "../list";
import { invalidateApi, useApiQuery } from "../query";
import { toast } from "../toast";
import type { SiteRow } from "../types";
import { ButtonLink, TextLink } from "../buttons";
import { DeleteAction } from "../confirm";
import { EmptyState, FailureBanner, MutedText, PageHeader } from "../ui";

export function SitesListPage() {
  useDocumentTitle("Sites");
  const { data, error, refetch } = useApiQuery<{ sites: SiteRow[] }>("/sites");
  const failure = useFailure(error, "Failed to load sites");

  async function remove(site: SiteRow) {
    await api.del(`/sites/${site.id}`);
    toast("ok", "Site deleted");
    await invalidateApi("/sites", "/pages", "/redirects", "/me"); // their addresses change
  }

  const newSite = (
    <Allowed perm={PERM.settingsEdit}>
      <ButtonLink to="/settings/sites/new" icon={<PlusIcon className="size-4" />}>
        New site
      </ButtonLink>
    </Allowed>
  );
  return (
    <div>
      <PageHeader title="Sites" description="Each hostname can serve its own part of the page tree." crumbs={[{ label: "Settings", url: "/settings" }, { label: "Sites" }]}>
        {newSite}
      </PageHeader>
      <FailureBanner failure={failure} retry={refetch} />
      {data?.sites.length === 0 ? (
        <EmptyState icon={<GlobeIcon className="size-5" />} title="No sites yet" description="A site says which page a hostname starts at." action={newSite} />
      ) : (
        <>
          <ListTable
            label="Sites"
            rows={data?.sites}
            error={error}
            id={(s) => s.id}
            columns={[
              {
                title: "Hostname",
                cell: (s) => (
                  <span className="flex flex-wrap items-center gap-2">
                    <TextLink to={`/settings/sites/${s.id}`} className="font-medium">
                      {s.port && s.port !== 80 ? `${s.hostname}:${s.port}` : s.hostname}
                    </TextLink>
                    {s.is_default_site && <Chip color="accent" variant="soft">Default</Chip>}
                  </span>
                ),
              },
              { title: "Site name", className: "text-muted", cell: (s) => s.site_name },
              { title: "Starts at", className: "text-muted", cell: (s) => s.root_page_title },
            ]}
            actions={(s) => (
              <>
                <RowActions resource="sites" target={{ id: s.id, label: s.hostname || s.site_name }} />
                <EditLink to={`/settings/sites/${s.id}`} name={s.hostname} perm={PERM.settingsEdit} />
                {!s.is_default_site && (
                  <Allowed perm={PERM.settingsEdit}>
                    <DeleteAction
                      of={s.hostname}
                      title="Delete this site?"
                      body={
                        <>
                          <strong>{s.hostname}</strong> will stop serving pages and its redirects. The pages themselves stay.
                        </>
                      }
                      action={() => remove(s)}
                    />
                  </Allowed>
                )}
              </>
            )}
          />
          <MutedText className="mt-3">The default site also answers for every hostname that is not in this list.</MutedText>
        </>
      )}
    </div>
  );
}
