import { Chip } from "@heroui/react";
import { Allowed, PERM } from "../auth";
import { api } from "../api";
import { RowActions } from "../extension-actions";
import { useDocumentTitle, useFailure } from "../hooks";
import { GlobeIcon, PlusIcon } from "../icons";
import { EditLink, ListTable } from "../list";
import { invalidateApi, useScreenQuery } from "../query";
import { useToast } from "../toast";
import type { SiteRow } from "../types";
import { ActionButton, DeleteAction, EmptyState, FailureBanner, LinkButton, MutedText, PageHeader } from "../ui";

export function SitesListPage() {
  const toast = useToast();
  useDocumentTitle("Sites");
  const { data, error, refetch } = useScreenQuery<{ sites: SiteRow[] }>("/sites");
  const failure = useFailure(error, "Failed to load sites");

  async function remove(site: SiteRow) {
    await api.del(`/sites/${site.id}`);
    toast("ok", "Site deleted");
    await invalidateApi("/sites", "/pages", "/redirects"); // their addresses change
  }

  const newSite = (
    <Allowed perm={PERM.settingsEdit}>
      <ActionButton to="/settings/sites/new" icon={<PlusIcon className="size-4" />}>
        New site
      </ActionButton>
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
                min: 180,
                cell: (s) => (
                  <span className="flex flex-wrap items-center gap-2">
                    <LinkButton to={`/settings/sites/${s.id}`} className="font-medium">
                      {s.port && s.port !== 80 ? `${s.hostname}:${s.port}` : s.hostname}
                    </LinkButton>
                    {s.is_default_site && <Chip color="accent" variant="soft">Default</Chip>}
                  </span>
                ),
              },
              { title: "Site name", min: 160, className: "text-muted", cell: (s) => s.site_name || "—" },
              { title: "Starts at", min: 180, className: "text-muted", cell: (s) => s.root_page_title || "—" },
            ]}
            actions={(s) => (
              <>
                <RowActions resource="sites" target={{ id: s.id, label: s.hostname || s.site_name }} />
                <EditLink to={`/settings/sites/${s.id}`} name={s.hostname} perm={PERM.settingsEdit} />
                {!s.is_default_site && (
                  <Allowed perm={PERM.settingsEdit}>
                    <DeleteAction
                      title="Delete this site?"
                      body={
                        <>
                          <strong>{s.hostname}</strong> will stop serving pages. The pages themselves stay.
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
