import { useParams } from "react-router-dom";
import { Allowed, PERM, useAuth } from "../auth";
import { api } from "../api";
import { useSnippetTypes } from "../blocks/chooserdata";
import { RowActions } from "../action-buttons";
import { useDocumentTitle } from "../hooks";
import { PlusIcon, SnippetIcon } from "../icons";
import { EditLink, ListPager, ListSearch, ListTable, useSearchList } from "../list";
import { invalidateApi } from "../query";
import { toast } from "../toast";
import { ButtonLink, TextLink } from "../buttons";
import { DeleteAction } from "../confirm";
import { EmptyState, FailureBanner, PageHeader } from "../ui";

type Row = { id: number; cells: string[] };
type ListData = { type_name: string; description?: string; headers: string[]; rows: Row[]; total: number };

export function SnippetsListPage() {
  const { table = "" } = useParams();
  const { hasPages } = useAuth();
  const path = `/snippets/${table}`;
  const list = useSearchList<ListData>(path, "the entries");
  const { data, failure, q, total } = list;
  const type = useSnippetTypes().find((t) => t.table === table);
  const name = data?.type_name ?? type?.display_name ?? "Snippets";
  useDocumentTitle(name);

  async function remove(row: Row) {
    await api.del(`${path}/${row.id}`);
    toast("ok", "Entry deleted");
    await invalidateApi("/snippets");
  }

  const newEntry = (
    <Allowed perm={PERM.snippetCreate}>
      <ButtonLink to={`${path}/new`} icon={<PlusIcon className="size-4" />}>
        New entry
      </ButtonLink>
    </Allowed>
  );
  const nameOf = (r: Row) => r.cells[0] || "entry";
  return (
    <div>
      <PageHeader
        title={name}
        description={data?.description || (hasPages ? "Used on any number of pages. A change shows on all of them." : undefined)}
        crumbs={type && !type.direct ? [{ label: "Snippets", url: "/snippets" }, { label: name }] : undefined}
      >
        {newEntry}
      </PageHeader>
      <FailureBanner failure={failure} retry={list.refetch} />
      {data && total === 0 && !q ? (
        <EmptyState
          icon={<SnippetIcon className="size-5" />}
          title={`No ${name.toLowerCase()} yet`}
          description={hasPages ? "An entry is written once and can be picked on every page." : "The entries are listed here."}
          action={newEntry}
        />
      ) : (
        <>
          <ListSearch list={list} placeholder={`Search ${name.toLowerCase()}`} noun="entry" nouns="entries" />
          <ListTable
            key={table}
            label={name}
            rows={data?.rows}
            error={list.error}
            id={(r) => r.id}
            nothing={q ? `No match for “${q}”.` : undefined}
            columns={(data?.headers ?? ["Name"]).map((title, i) => ({
              title,
              className: i ? "text-muted" : undefined,
              cell: (r: Row) =>
                i ? (
                  r.cells[i]
                ) : (
                  <TextLink to={`${path}/${r.id}`} className="font-medium">
                    {r.cells[0] || "(untitled)"}
                  </TextLink>
                ),
            }))}
            actions={(r) => (
              <>
                <RowActions resource="snippets" target={{ id: r.id, label: nameOf(r), type: table }} />
                <EditLink to={`${path}/${r.id}`} name={nameOf(r)} perm={PERM.snippetEdit} />
                <Allowed perm={PERM.snippetDelete}>
                  <DeleteAction
                    title="Delete this entry?"
                    body={
                      <>
                        <strong>{nameOf(r)}</strong> will be removed. Pages that show it will lose it. This cannot be undone.
                      </>
                    }
                    action={() => remove(r)}
                  />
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
