// Server state for the admin: one TanStack Query client for the whole SPA.
//
// The admin's data is the JSON API, and a screen's parameters are already in the
// URL it asks for — so the path *is* the cache key. Two screens that ask for the
// same path (a list and the picker inside a modal, a page and the same page in
// another tab) share one request and one answer, and going back to a list paints
// from the cache while it revalidates in the background.
//
// What stays outside: writes. A save or a delete is not cached state, it is an
// action with a result the calling form wants to see, so it goes through api.*
// and then says which resources changed (invalidateApi).

import { QueryClient, QueryClientProvider, useQuery, type QueryKey, type UseQueryOptions } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { ApiError, api } from "./api";

// Admin defaults:
//   - 4xx is an answer, not a hiccup: a refusal is never retried, a 5xx is.
//   - A short staleTime. Data is refetched when a screen mounts on stale data
//     (the "I just changed this elsewhere" case) but not when two components
//     mount together (the double-fetch the pickers used to make).
//   - No refetch on window focus: an editor tabbing back into a half-filled form
//     should not find every list behind it changing under them.
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => error instanceof ApiError && error.status >= 500 && count < 2,
      staleTime: 30_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
    },
  },
});

export function QueryProvider({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

// apiKey is the cache key of a GET path.
export function apiKey(path: string): QueryKey {
  return ["api", path];
}

// useApiQuery is a GET as a query. opts is for what a call site knows better
// than the defaults: a longer staleTime for something that rarely changes
// ("/me"), placeholderData to keep a previous page of a list on screen while the
// next one loads, or enabled to hold a request until its parameters are known.
export function useApiQuery<T>(
  path: string,
  opts?: Omit<UseQueryOptions<T, Error, T, QueryKey>, "queryKey" | "queryFn">
) {
  return useQuery<T, Error, T, QueryKey>({
    queryKey: apiKey(path),
    queryFn: () => api.get<T>(path),
    ...opts,
  });
}

// fetchApiQuery is a one-shot read that is not tied to a component's lifetime:
// a "compare these two revisions" button, which wants one answer now and keeps
// it in local state until the editor asks again. It is cached and deduped by
// path like everything else, so asking twice for the same answer costs one
// request, and it keeps api.get in one place (here).
export function fetchApiQuery<T>(path: string): Promise<T> {
  return queryClient.fetchQuery({ queryKey: apiKey(path), queryFn: () => api.get<T>(path) });
}

// invalidateApi drops the cached answers under one or more path prefixes. It is
// what a write calls: every screen that reads the resource it changed must ask
// again. A prefix covers a whole resource — invalidateApi("/pages") drops the
// tree, a single page and every listing of it — so a call site names the
// resource, not the exact URLs it happens to know about.
export function invalidateApi(...prefixes: string[]): Promise<void> {
  return Promise.all(
    prefixes.map((prefix) =>
      queryClient.invalidateQueries({
        predicate: (q) => typeof q.queryKey[1] === "string" && (q.queryKey[1] as string).startsWith(prefix),
      })
    )
  ).then(() => undefined);
}

// resetApiCache forgets everything. Signing in or out does this: the next
// account must not be shown the previous one's cached screens.
export function resetApiCache() {
  queryClient.clear();
}
