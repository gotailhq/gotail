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

// backTo is the address of a list as it was left. A search and a choice such as Drafts are of every section.
export function backTo(list: string): string {
  const [left, wanted] = [lastList, list].map((address) => new URL(address, "http://admin"));
  const isOfAll = left.searchParams.has("q") || left.searchParams.has("show");
  const isSame = left.pathname === wanted.pathname && (isOfAll || left.searchParams.get("section") === wanted.searchParams.get("section"));
  return lastList && isSame ? lastList : list;
}

// backFromDeleted is backTo for a page that is gone. So may be the section whose list was left, unless it is above that page.
export function backFromDeleted(crumbs: Crumb[]): string {
  const above = crumbs.slice(0, -1).map((c) => new URL(c.url ?? "/pages", "http://admin"));
  const to = new URL(backTo(crumbs.at(-2)?.url ?? "/pages"), "http://admin");
  if (!above.some((list) => list.searchParams.get("section") === to.searchParams.get("section"))) to.searchParams.delete("section");
  return to.pathname + to.search;
}

// sectionsAbove are the pages above the one that the path ends with, from the top.
export const sectionsAbove = (crumbs: Crumb[]) => crumbs.slice(1, -1).map((c) => ({ id: Number(new URL(c.url!, "http://admin").searchParams.get("section")), title: c.label }));

// withWayBack lets the path above a record lead to its list as that was left.
export const withWayBack = (crumbs: Crumb[]) => crumbs.map((c, i) => (i === crumbs.length - 2 && c.url ? { ...c, url: backTo(c.url) } : c));

// useChangeAddress changes what the address says now. What the screen was drawn with may be older: a slow phone is not done with one click
// at the next.
export function useChangeAddress() {
  const setParams = useSearchParams()[1];
  return (change: (address: URLSearchParams) => void) => {
    const address = new URLSearchParams(window.location.search);
    change(address);
    setParams(address, { replace: true, preventScrollReset: true });
  };
}

// The search box and the page number of a list, which its address keeps. q follows the box
// after a pause, and starts at page 1 again.
export function useListSearch() {
  const { pathname, search, key } = useLocation();
  const how = useNavigationType();
  const [params] = useSearchParams();
  const change = useChangeAddress();
  const q = params.get("q") ?? "";
  const page = Math.max(1, Math.trunc(Number(params.get("page"))) || 1);
  const [query, setQuery] = useState(q);
  const go = (q: string, page: number) =>
    change((address) => {
      address.delete("q");
      address.delete("page");
      if (q) address.set("q", q);
      if (page > 1) address.set("page", String(page));
    });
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
