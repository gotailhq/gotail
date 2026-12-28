// The address of a list: its search and its page, and the way back to it from a record.

import { useEffect, useState } from "react";
import { NavigationType, useLocation, useNavigationType, useSearchParams } from "react-router-dom";
import type { Crumb } from "./types";

let lastList = "";

const isBelow = (pathname: string, list: string) => pathname.startsWith(`${list.split("?")[0]}/`);

// useLastList forgets the list that was left when another part of the admin is opened.
export function useLastList() {
  const { pathname } = useLocation();
  useEffect(() => {
    if (pathname !== lastList.split("?")[0] && !isBelow(pathname, lastList)) lastList = "";
  }, [pathname]);
}

// backTo is the address of a list as it was left. A search is of every section.
export function backTo(list: string): string {
  const [left, wanted] = [lastList, list].map((address) => new URL(address, "http://admin"));
  const isSame = left.pathname === wanted.pathname && (left.searchParams.has("q") || left.searchParams.get("section") === wanted.searchParams.get("section"));
  return lastList && isSame ? lastList : list;
}

// withWayBack lets the path above a record lead to its list as that was left.
export const withWayBack = (crumbs: Crumb[]) => crumbs.map((c, i) => (i === crumbs.length - 2 && c.url ? { ...c, url: backTo(c.url) } : c));

// The search box and the page number of a list, which its address keeps. q follows the box
// after a pause, and starts at page 1 again.
export function useListSearch() {
  const { pathname, search, key } = useLocation();
  const how = useNavigationType();
  const [params, setParams] = useSearchParams();
  const q = params.get("q") ?? "";
  const page = Math.max(1, Math.trunc(Number(params.get("page"))) || 1);
  const [query, setQuery] = useState(q);
  const go = (q: string, page: number) =>
    setParams(
      (now) => {
        const next = new URLSearchParams(now);
        next.delete("q");
        next.delete("page");
        if (q) next.set("q", q);
        if (page > 1) next.set("page", String(page));
        return next;
      },
      { replace: true, preventScrollReset: true }
    );
  useEffect(() => {
    if (!lastList || !isBelow(pathname, lastList)) lastList = pathname + search; // the history of a page is no list to go back to
    if (how !== NavigationType.Replace) setQuery(q); // from a link, or the browser's Back
  }, [key]);
  useEffect(() => {
    if (query.trim() === q) return;
    const t = setTimeout(() => go(query.trim(), 1), 300);
    return () => clearTimeout(t);
  }, [query]);
  return { query, setQuery, q, page, setPage: (page: number) => go(q, page) };
}
