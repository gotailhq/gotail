// What the list screens share.

import { useEffect, useLayoutEffect, useRef, useState, type ReactNode, type Ref } from "react";
import { Pagination, SearchField } from "@heroui/react";
import { keepPreviousData } from "@tanstack/react-query";
import { useCan } from "./auth";
import { CHOOSER_PER_PAGE, listParams } from "./blocks/chooserdata";
import { count } from "./format";
import { useFailure } from "./hooks";
import { useListSearch } from "./list-address";
import { ChevronLeftIcon, ChevronRightIcon, EyeIcon, PencilIcon } from "./icons";
import { useApiQuery } from "./query";
import { IconLink } from "./buttons";
import { MutedText } from "./ui";

export type Column<T> = {
  title: ReactNode;
  // Without a value there is a dash, and in an item nothing.
  cell: (row: T) => ReactNode;
  className?: string;
  // The column whose text names the row, instead of the first.
  names?: boolean;
  leads?: boolean; // a box or a picture, without a label
};

const Bar = ({ width }: { width: number }) => <span className="block h-4 animate-pulse rounded bg-surface-secondary" style={{ width: `${width}%` }} />;

// ListTable looks like HeroUI's Table, whose rows the Tab key cannot reach. Without room, each row is an item (.item-list).
export function ListTable<T>({ label, columns, rows, error, id, rowClass, rowRef, bodyRef, actions, hasWideActions, nothing, fits }: {
  label: string;
  columns: Column<T>[];
  // Grey bars take their place while they load, and nothing after an error.
  rows?: T[];
  error: Error | null;
  id: (row: T) => string | number;
  rowClass?: (row: T) => string;
  rowRef?: (row: T) => Ref<HTMLTableRowElement>;
  bodyRef?: Ref<HTMLTableSectionElement>;
  actions?: (row: T) => ReactNode;
  hasWideActions?: boolean;
  // Stands in for the rows when there are none.
  nothing?: string;
  fits?: boolean; // it stays a table in any case
}) {
  if (!rows && error) return null;
  const naming = Math.max(0, columns.findIndex((c) => c.names));
  const heads = columns.map((c) => c.title);
  if (actions) heads.push(<span className="sr-only">Actions</span>);
  const drawRow = (key: string | number, classes: string, valueOf: (c: Column<T>, i: number) => ReactNode, buttons: ReactNode, ref?: Ref<HTMLTableRowElement>) => (
    <tr key={key} ref={ref} className={`table__row ${classes}`}>
      {columns.map((c, i) => {
        const value = valueOf(c, i);
        const isEmpty = !value && value !== 0;
        return i === naming ? (
          <th key={i} scope="row" className={`table__cell text-start font-normal ${c.className ?? ""}`}>
            {value}
          </th>
        ) : (
          <td
            key={i}
            className={`table__cell ${c.leads ? "item-lead" : ""} ${isEmpty ? "item-empty" : ""} ${c.className ?? ""}`}
            data-label={c.leads ? undefined : c.title}
          >
            <div>{isEmpty ? <span className="text-muted">—</span> : value}</div>
          </td>
        );
      })}
      {actions && (
        <td className={`table__cell ${hasWideActions ? "item-wide-buttons" : "item-buttons"}`}>
          <div className="flex items-center justify-end gap-1">{buttons}</div>
        </td>
      )}
    </tr>
  );
  return (
    <div className={`table-card ${fits ? "" : "item-list"}`}>
      <div className="table-root table-root--secondary">
        <div className="table__scroll-container">
          <table aria-label={label} aria-busy={!rows} className="table__content">
            <thead className="table__header">
              <tr>
                {heads.map((title, i) => (
                  <th key={i} scope="col" className="table__column">
                    {title}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody ref={bodyRef} className="table__body">
              {!rows && [0, 1, 2, 3].map((i) => drawRow(i, "late", (_, at) => <Bar width={70 - ((i + at) % 3) * 15} />, null))}
              {rows?.length === 0 && (
                <tr className="table__row">
                  <td colSpan={heads.length} className="table__cell text-muted">
                    {nothing ?? "Nothing on this page."}
                  </td>
                </tr>
              )}
              {rows?.map((row) => drawRow(id(row), rowClass?.(row) ?? "", (c) => c.cell(row), actions?.(row), rowRef?.(row)))}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

// EditLink is a pencil, or an eye for somebody who may only look.
export function EditLink({ to, name, perm }: { to: string; name: string; perm: string }) {
  const mayEdit = useCan()(perm);
  const Icon = mayEdit ? PencilIcon : EyeIcon;
  return <IconLink to={to} label={`${mayEdit ? "Edit" : "Open"} ${name}`} icon={<Icon className="size-4" />} />;
}

// filters are sent along with the search.
export function useSearchList<D extends { total: number }>(path: string, what: string, opts: { filters?: Record<string, string> | string[][]; staleTime?: number } = {}) {
  const search = useListSearch();
  const { data, error, refetch, isPlaceholderData } = useApiQuery<D>(`${path}?${listParams(search.q, search.page, opts.filters)}`, {
    placeholderData: keepPreviousData,
    ...(opts.staleTime !== undefined && { staleTime: opts.staleTime }),
  });
  return { ...search, data: withoutNothing(data, isPlaceholderData, search.q), total: data?.total, isFromBefore: isPlaceholderData, error, failure: useFailure(error, `Failed to load ${what}`), refetch };
}

// withoutNothing leaves out what a search has not found once it is cleared: the whole list is not empty because of that.
export const withoutNothing = <D extends { total: number }>(data: D | undefined, isFromBefore: boolean, q: string) => (isFromBefore && !q && data?.total === 0 ? undefined : data);

type SearchList = ReturnType<typeof useListSearch> & { total?: number; isFromBefore?: boolean };

const pagesOf = ({ total = 0 }: SearchList) => Math.ceil(total / CHOOSER_PER_PAGE);

// children are filters, which may have to stay in the line of the search, and action is a button behind the number of rows.
export function ListSearch({ list, placeholder, noun, nouns, children, isOneLine, action }: { list: SearchList; placeholder: string; noun: string; nouns?: string; children?: ReactNode; isOneLine?: boolean; action?: ReactNode }) {
  return (
    <div className={`mb-3 flex flex-wrap items-center gap-x-4 gap-y-2 ${action ? "md:flex-nowrap" : isOneLine ? "sm:flex-nowrap" : ""}`}>
      <div className={`w-full min-w-0 ${children ? "sm:max-w-xs" : "sm:max-w-md"}`}>
        <SearchInput value={list.query} onChange={list.setQuery} placeholder={placeholder} />
      </div>
      {children}
      {list.total !== undefined && (
        <div role="status" className="ml-auto whitespace-nowrap">
          <MutedText>
            {count(list.total, noun, nouns)}
            {list.q && !list.isFromBefore && " found"}
            {pagesOf(list) > 1 && !list.isFromBefore && <span className="sr-only">, page {list.page} of {pagesOf(list)}</span>}
          </MutedText>
        </div>
      )}
      {action}
    </div>
  );
}

export function ListPager({ list }: { list: SearchList }) {
  if (list.total === undefined) return null; // the pager would go back to the first page
  return <Pager page={list.page} totalPages={pagesOf(list)} onPage={list.setPage} />;
}

const BUTTON = 40; // of the pager on a phone, with the gap beside it

export function Pager({ page, totalPages, onPage }: { page: number; totalPages: number; onPage: (p: number) => void }) {
  // Deleting the last rows can leave the list on a page that is gone.
  const last = Math.max(1, totalPages);
  useEffect(() => {
    if (page > last) onPage(last);
  }, [page, last, onPage]);
  const isShown = Number.isFinite(totalPages) && totalPages > 1;
  const box = useRef<HTMLElement>(null);
  const [room, setRoom] = useState(Infinity);
  useLayoutEffect(() => {
    if (!isShown) return;
    const look = () => setRoom(box.current!.offsetWidth || Infinity);
    look();
    const watch = new ResizeObserver(look);
    watch.observe(box.current!);
    return () => watch.disconnect();
  }, [isShown]);
  if (!isShown) return null;
  // Whoever uses the keyboard goes on at the first row, and does not walk back through all of them.
  const turn = (next: number, { pointerType }: { pointerType: string }) => {
    onPage(next);
    if (pointerType !== "keyboard" && pointerType !== "virtual") return;
    const list = [...box.current!.parentElement!.querySelectorAll<HTMLElement>("table, [role=listbox], ul:not(table *)")].filter((el) => !box.current!.contains(el)).at(-1)!;
    if (!list.hasAttribute("tabindex")) list.tabIndex = -1; // or it could not have the keyboard
    list.focus({ preventScroll: true });
    list.scrollIntoView();
  };
  const windows = [2, 1, 0].map((around) => pagerWindow(page, totalPages, around));
  const pages = windows.find((numbers) => (numbers.length + 2) * BUTTON <= room) ?? windows[2];
  return (
    <Pagination.Root ref={box} className="mt-3 justify-end">
      <Pagination.Content className="max-sm:self-center">
        <Pagination.Item>
          <Pagination.Previous aria-label="Previous page" isDisabled={page <= 1} onPress={(e) => turn(page - 1, e)}>
            <Pagination.PreviousIcon>
              <ChevronLeftIcon className="size-4" />
            </Pagination.PreviousIcon>
          </Pagination.Previous>
        </Pagination.Item>
        {pages.map((p, i) =>
          p === null ? (
            <Pagination.Item key={`gap-${i}`}>
              <Pagination.Ellipsis />
            </Pagination.Item>
          ) : (
            <Pagination.Item key={p}>
              <Pagination.Link isActive={p === page} onPress={(e) => turn(p, e)}>
                {p}
              </Pagination.Link>
            </Pagination.Item>
          )
        )}
        <Pagination.Item>
          <Pagination.Next aria-label="Next page" isDisabled={page >= totalPages} onPress={(e) => turn(page + 1, e)}>
            <Pagination.NextIcon>
              <ChevronRightIcon className="size-4" />
            </Pagination.NextIcon>
          </Pagination.Next>
        </Pagination.Item>
      </Pagination.Content>
    </Pagination.Root>
  );
}

// pagerWindow has the first and the last page, and those around the current one. null is a gap.
function pagerWindow(page: number, total: number, around: number): (number | null)[] {
  const shown = Array.from({ length: total }, (_, i) => i + 1).filter((p) => (around === 2 && total <= 7) || p === 1 || p === total || Math.abs(p - page) <= around);
  return shown.flatMap((p, i) => (i > 0 && p > shown[i - 1] + 1 ? [null, p] : [p]));
}

export function SearchInput({ value, onChange, placeholder = "Search" }: { value: string; onChange: (v: string) => void; placeholder?: string }) {
  return (
    <SearchField.Root aria-label={placeholder} value={value} onChange={onChange} fullWidth>
      <SearchField.Group>
        <SearchField.SearchIcon />
        <SearchField.Input className="min-w-0" placeholder={placeholder} />
        {value && <SearchField.ClearButton onPress={() => onChange("")} />}
      </SearchField.Group>
    </SearchField.Root>
  );
}
