import { useParams } from "react-router-dom";
import { Allowed, PERM, useAuth } from "../auth";
import { api } from "../api";
import { useSnippetTypes, type SnippetRow } from "../blocks/chooserdata";
import { inSentence } from "../blocks/snippet-chooser";
import { RowActions } from "../action-buttons";
import { useDocumentTitle } from "../hooks";
import { PlusIcon, SnippetIcon } from "../icons";
import { FilterBar, useFilterParams, useFilters } from "../filters";
import { count } from "../format";
import { EditLink, ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { ButtonLink, TextLink } from "../buttons";
import { DeleteAction } from "../confirm";
import { deletionOf, questionOf, toastDeleted, TrashLink, type Trashed } from "../trash";
import { EmptyState, FailureBanner, PageHeader } from "../ui";
import type { FieldView } from "../types";
import { kindOfEntry } from "../uses";

type ListData = { type_name: string; description?: string; filters?: FieldView[]; headers: string[]; rows: SnippetRow[]; total: number };

export function SnippetsListPage() {
  const { table = "" } = useParams();
  const { hasPages } = useAuth();
  const path = `/snippets/${table}`;
  const list = useSearchList<ListData>(path, "the entries", { filters: useFilterParams() });
  const { data, failure, q, total } = list;
  const filters = useFilters(data?.filters);
  const isFiltered = filters.inUse.length > 0;
  const type = useSnippetTypes().find((t) => t.table === table);
  const isOnPages = hasPages && type?.pickable;
  const name = data?.type_name ?? type?.display_name ?? "Snippets";
  useDocumentTitle(name);

  async function remove(row: SnippetRow) {
    const gone = await api.del<Trashed>(`${path}/${row.id}`);
    toastDeleted("Entry deleted", [gone], "/snippets");
    await invalidateApi("/snippets");
  }

  const newEntry = (
    <Allowed perm={PERM.snippetCreate}>
      <ButtonLink to={`${path}/new`} icon={<PlusIcon className="size-4" />}>
        New entry
      </ButtonLink>
    </Allowed>
  );
  const nameOf = (r: SnippetRow) => r.name || r.cells[0] || "entry";
  return (
    <div>
      <PageHeader
        title={name}
        description={data?.description || (isOnPages ? "Used on any number of pages. A change shows on all of them." : undefined)}
        crumbs={type && !type.direct ? [{ label: "Snippets", url: "/snippets" }, { label: name }] : undefined}
      >
        {type?.has_trash && <TrashLink kind={`snippet:${table}`} perm={PERM.snippetDelete} />}
        {newEntry}
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      {data && total === 0 && !q && !isFiltered ? (
        <EmptyState
          icon={<SnippetIcon className="size-5" />}
          title={`No ${inSentence(name)} yet`}
          description={isOnPages ? "An entry is written once and can be picked on every page." : "The entries are listed here."}
          action={newEntry}
        />
      ) : (
        <>
          <ListSearch list={list} placeholder={`Search ${inSentence(name)}`} noun="entry" nouns="entries" isOneLine>
            {filters.all.length > 0 && <FilterBar filters={filters} found={count(total ?? 0, "entry", "entries")} />}
          </ListSearch>
          <ListTable
            key={table}
            label={name}
            rows={data?.rows}
            error={list.error}
            id={(r) => r.id}
            nothing={q ? `No match for “${q}”.` : isFiltered ? "Nothing matches these filters." : undefined}
            columns={(data?.headers.length ? data.headers : ["Name"]).map((title, i) => ({
              title,
              className: i ? "text-muted" : undefined,
              cell: (r: SnippetRow) =>
                i ? (
                  r.cells[i]
                ) : (
                  <TextLink to={`${path}/${r.id}`} className="font-medium">
                    {r.cells[0] || r.name || "(untitled)"}
                  </TextLink>
                ),
            }))}
            actions={(r) => (
              <>
                <RowActions resource="snippets" target={{ id: r.id, label: nameOf(r), type: table }} />
                <EditLink to={`${path}/${r.id}`} name={nameOf(r)} perm={PERM.snippetEdit} />
                <Allowed perm={PERM.snippetDelete}>
                  <DeleteAction of={nameOf(r)} title={questionOf(nameOf(r))} body={deletionOf(kindOfEntry(type), `${path}/${r.id}`, !type?.has_trash)} action={() => remove(r)} />
                </Allowed>
              </>
            )}
          />
          <ListPager list={list} />
        </>
      )}
    </div>
  );
}
