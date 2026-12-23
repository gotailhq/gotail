import { CardGrid, TypeCard } from "../cards";
import { useDocumentTitle, useFailure } from "../hooks";
import { SnippetIcon } from "../icons";
import { useApiQuery } from "../query";
import type { TypeEntry } from "../types";
import { EmptyState, FailureBanner, PageHeader } from "../ui";

// Leaves out the types with a sidebar entry of their own.
export function useCountedSnippets(enabled = true) {
  const { data, error, refetch } = useApiQuery<{ types: TypeEntry[] }>("/snippet-types?counts=true", { staleTime: 0, enabled });
  return { types: data?.types.filter((t) => !t.direct), error, refetch };
}

export function SnippetCards({ types, title }: { types: TypeEntry[]; title?: string }) {
  return (
    <CardGrid title={title}>
      {types.map((t) => (
        <TypeCard key={t.table} type={t} to={`/snippets/${t.table}`} fallback={<SnippetIcon className="size-4" />} />
      ))}
    </CardGrid>
  );
}

export function SnippetsIndexPage() {
  const { types, error, refetch } = useCountedSnippets();
  const failure = useFailure(error, "Failed to load snippets");
  useDocumentTitle("Snippets");
  return (
    <div>
      <PageHeader title="Snippets" description="Content that several pages share. A change shows on every page that uses it." />
      <FailureBanner failure={failure} retry={refetch} />
      {types?.length === 0 && (
        <EmptyState icon={<SnippetIcon className="size-5" />} title="This site has no snippets" description="The developers of the site decide which kinds there are." />
      )}
      {types && <SnippetCards types={types} />}
    </div>
  );
}
