// What the list screens share.

import type { ReactNode } from "react";
import { keepPreviousData } from "@tanstack/react-query";
import { useCan } from "./auth";
import { CHOOSER_PER_PAGE, listParams } from "./blocks/chooserdata";
import { count } from "./format";
import { useFailure, useListSearch } from "./hooks";
import { EyeIcon, PencilIcon } from "./icons";
import { useScreenQuery } from "./query";
import { IconLink, MutedText, Pager, PlainTable, SearchInput } from "./ui";

export type Column<T> = {
  title: ReactNode;
  // Needed when the title is not a text.
  key?: string;
  cell: (row: T) => ReactNode;
  min?: number;
  className?: string;
  // The column whose text names the row for a screen reader, instead of the first.
  names?: boolean;
};

export function ListTable<T>({ label, columns, rows, error, id, actions, nothing }: {
  label: string;
  columns: Column<T>[];
  // Grey bars take their place while they load, and nothing after an error.
  rows?: T[];
  error: Error | null;
  id: (row: T) => string | number;
  actions?: (row: T) => ReactNode;
  // Stands in for the rows when there are none.
  nothing?: string;
}) {
  if (!rows && error) return null;
  const naming = Math.max(0, columns.findIndex((c) => c.names));
  const heads = columns.map((c) => ({ key: c.key ?? String(c.title), title: c.title, min: c.min }));
  if (actions) heads.push({ key: "actions", title: <span className="sr-only">Actions</span>, min: undefined });
  return (
    <PlainTable label={label} isBusy={!rows} columns={heads}>
      {!rows &&
        [0, 1, 2, 3].map((i) => (
          <tr key={i} className="table__row late">
            {heads.map((c, at) => (
              <td key={c.key} className="table__cell">
                <span className="block h-4 animate-pulse rounded bg-surface-secondary" style={{ width: `${70 - ((i + at) % 3) * 15}%` }} />
              </td>
            ))}
          </tr>
        ))}
      {rows?.length === 0 && (
        <tr className="table__row">
          <td colSpan={heads.length} className="table__cell text-muted">
            {nothing ?? "Nothing on this page."}
          </td>
        </tr>
      )}
      {rows?.map((row) => (
        <tr key={id(row)} className="table__row">
          {columns.map((c, i) =>
            i === naming ? (
              <th key={heads[i].key} scope="row" className={`table__cell text-start font-normal ${c.className ?? ""}`}>
                {c.cell(row)}
              </th>
            ) : (
              <td key={heads[i].key} className={`table__cell ${c.className ?? ""}`}>
                {c.cell(row)}
              </td>
            )
          )}
          {actions && (
            <td className="table__cell">
              <div className="flex items-center justify-end gap-1">{actions(row)}</div>
            </td>
          )}
        </tr>
      ))}
    </PlainTable>
  );
}

// EditLink is a pencil, or an eye for somebody who may only look.
export function EditLink({ to, name, perm }: { to: string; name: string; perm: string }) {
  const mayEdit = useCan()(perm);
  const Icon = mayEdit ? PencilIcon : EyeIcon;
  return <IconLink to={to} label={`${mayEdit ? "Edit" : "Open"} ${name}`} icon={<Icon className="size-4" />} />;
}

// filters are sent along with the search.
export function useSearchList<D extends { total: number }>(path: string, what: string, opts: { filters?: Record<string, string>; staleTime?: number } = {}) {
  const search = useListSearch();
  const { data, error, refetch } = useScreenQuery<D>(`${path}?${listParams(search.q, search.page, opts.filters)}`, {
    placeholderData: keepPreviousData,
    ...(opts.staleTime !== undefined && { staleTime: opts.staleTime }),
  });
  return { ...search, data, total: data?.total, error, failure: useFailure(error, `Failed to load ${what}`), refetch };
}

type SearchList = ReturnType<typeof useListSearch> & { total?: number };

export function ListSearch({ list, placeholder, noun, nouns, children }: { list: SearchList; placeholder: string; noun: string; nouns?: string; children?: ReactNode }) {
  return (
    <div className="mb-3 flex flex-wrap items-center gap-x-4 gap-y-2">
      <div className={`w-full ${children ? "sm:max-w-xs" : "sm:max-w-md"}`}>
        <SearchInput value={list.query} onChange={list.setQuery} placeholder={placeholder} />
      </div>
      {children}
      {list.total !== undefined && (
        <MutedText className="ml-auto">
          {count(list.total, noun, nouns)}
          {list.q && " found"}
        </MutedText>
      )}
    </div>
  );
}

export function ListPager({ list }: { list: SearchList }) {
  if (list.total === undefined) return null; // the pager would go back to the first page
  return <Pager page={list.page} totalPages={Math.ceil(list.total / CHOOSER_PER_PAGE)} onPage={list.setPage} />;
}
