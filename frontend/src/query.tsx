// Reads of the JSON API, cached by path. After a write through api.* comes invalidateApi for what it changed.

import { QueryClient, QueryClientProvider, useQuery, type QueryKey, type UseQueryOptions } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { ApiError, api, SIGNED_IN } from "./api";
import { askAlong, wasAsked } from "./opening";

// Only a 5xx is retried. There is no refetch on window focus, so that nothing changes
// under an editor who comes back to a half-filled form.
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => error instanceof ApiError && error.status >= 500 && count < 2,
      networkMode: "always", // or a screen waits in silence for the connection, even that of a site on the same computer
      refetchOnReconnect: true,
      staleTime: 30_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      structuralSharing: false, // a form must see every answer, even one like the last
    },
  },
});

// What could not be read without a session is read now.
window.addEventListener(SIGNED_IN, () => void queryClient.refetchQueries({ type: "active", predicate: ({ state }) => state.error instanceof ApiError && state.error.status === 401 }));

export function QueryProvider({ children }: { children: ReactNode }) {
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

export function apiKey(path: string): QueryKey {
  return ["api", path];
}

export function useApiQuery<T>(
  path: string,
  opts?: Omit<UseQueryOptions<T, Error, T, QueryKey>, "queryKey" | "queryFn">
) {
  const ask = { queryKey: apiKey(path), queryFn: () => api.get<T>(path) };
  const once = wasAsked(path) && { retryOnMount: false, staleTime: Math.max(1000, Number(opts?.staleTime ?? Infinity)) }; // or it asks twice
  const result = useQuery<T, Error, T, QueryKey>({ ...ask, ...opts, ...once });
  if (result.isPending && opts?.enabled !== false) askAlong(path, () => queryClient.prefetchQuery(ask));
  return result;
}

export const forgetApi = (path: string) => queryClient.removeQueries({ queryKey: apiKey(path) });
export const stopApi = (path: string) => queryClient.cancelQueries({ queryKey: apiKey(path) });
export const answerApi = (path: string, answer: unknown) => queryClient.setQueryData(apiKey(path), answer);

export function fetchApiQuery<T>(path: string): Promise<T> {
  return queryClient.fetchQuery({ queryKey: apiKey(path), queryFn: () => api.get<T>(path) });
}

// invalidateApi marks every cached path with one of these prefixes as stale, and reloads
// the ones on screen. invalidateApi("/pages") covers the tree, every page and the search.
export function invalidateApi(...prefixes: string[]): Promise<void> {
  // Any change may put something on another page. A screen would show the old list first.
  queryClient.removeQueries({ type: "inactive", predicate: (q) => String(q.queryKey[1]).includes("/uses") });
  return Promise.all(
    [...prefixes, "/search"].map((prefix) =>
      queryClient.invalidateQueries({
        predicate: (q) => typeof q.queryKey[1] === "string" && (q.queryKey[1] as string).startsWith(prefix),
      })
    )
  ).then(() => undefined);
}
