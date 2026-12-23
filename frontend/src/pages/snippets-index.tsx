import { Allowed, PERM } from "../auth";
import { typeIcon } from "../cards";
import { useDocumentTitle, useFailure } from "../hooks";
import { PlusIcon, SnippetIcon } from "../icons";
import { ListTable } from "../list";
import { useScreenQuery } from "../query";
import type { TypeEntry } from "../types";
import { EmptyState, FailureBanner, IconLink, LinkButton, MutedText, PageHeader } from "../ui";

export function SnippetsIndexPage() {
  const { data, error, refetch } = useScreenQuery<{ types: TypeEntry[] }>("/snippet-types?counts=true", { staleTime: 0 });
  const types = data?.types.filter((t) => !t.direct); // those have a sidebar entry of their own
  const failure = useFailure(error, "Failed to load snippets");
  useDocumentTitle("Snippets");
  return (
    <div>
      <PageHeader title="Snippets" description="Content that several pages share. A change shows on every page that uses it." />
      <FailureBanner failure={failure} retry={refetch} />
      {types?.length === 0 ? (
        <EmptyState icon={<SnippetIcon className="size-5" />} title="This site has no snippets" description="The developers of the site decide which kinds there are." />
      ) : (
        <ListTable
          label="Snippets"
          rows={types}
          error={error}
          id={(t) => t.table}
          columns={[
            {
              title: "Kind",
              min: 180,
              cell: (t) => (
                <span className="flex items-start gap-3">
                  <span className="mt-1 text-muted">{typeIcon(t.icon, <SnippetIcon className="size-4" />)}</span>
                  <span>
                    <LinkButton to={`/snippets/${t.table}`} className="font-medium">
                      {t.display_name}
                    </LinkButton>
                    {t.description && <MutedText className="block text-xs">{t.description}</MutedText>}
                  </span>
                </span>
              ),
            },
            { title: "Entries", className: "text-muted", cell: (t) => t.count ?? "–" },
          ]}
          actions={(t) => (
            <Allowed perm={PERM.snippetCreate}>
              <IconLink to={`/snippets/${t.table}/new`} label={`New entry in ${t.display_name}`} icon={<PlusIcon className="size-4" />} />
            </Allowed>
          )}
        />
      )}
    </div>
  );
}
