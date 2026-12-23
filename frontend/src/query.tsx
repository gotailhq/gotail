// Reads of the JSON API, cached by path. After a write through api.* comes invalidateApi for what it changed.

import { QueryClient, QueryClientProvider, useQuery, type QueryKey, type UseQueryOptions } from "@tanstack/react-query";
import { Suspense, useEffect, useRef, type ReactNode } from "react";
import { ApiError, api } from "./api";

// Only a 5xx is retried. There is no refetch on window focus, so that nothing changes
// under an editor who comes back to a half-filled form.
export const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      retry: (count, error) => error instanceof ApiError && error.status >= 500 && count < 2,
      staleTime: 30_000,
      gcTime: 5 * 60_000,
      refetchOnWindowFocus: false,
      structuralSharing: false, // a form must see every answer, even one like the last
    },
  },
});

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
  return useQuery<T, Error, T, QueryKey>({
    queryKey: apiKey(path),
    queryFn: () => api.get<T>(path),
    ...opts,
  });
}

// A screen that waits for its data leaves the one before it on show for a moment: a quick answer makes no
// gap then. It works because the router opens screens in a transition.
const PATIENCE = 300;
let isScreenShown = false;
const held = new Map<string, { isOver: boolean; end: Promise<void> }>();

export function ScreenHolder({ children }: { children: ReactNode }) {
  useEffect(() => {
    isScreenShown = true;
    return () => void (isScreenShown = false);
  }, []);
  return <Suspense fallback={null}>{children}</Suspense>;
}

function hold(key: string, load: () => Promise<unknown>) {
  if (!held.has(key)) {
    const wait = Promise.race([load().catch(() => undefined), new Promise((done) => setTimeout(done, PATIENCE))]);
    const one = { isOver: false, end: wait.then(() => void (one.isOver = true)) };
    held.set(key, one);
    setTimeout(() => held.delete(key), 5 * PATIENCE);
  }
  const { isOver, end } = held.get(key)!;
  if (!isOver) throw end; // for Suspense
}

// useScreenQuery is useApiQuery for what a screen cannot be drawn without. needs loads what else the answer calls for.
export function useScreenQuery<T>(path: string, opts: Parameters<typeof useApiQuery<T>>[1] = {}, needs?: (data: T) => unknown) {
  const shown = useRef("");
  const once = held.has(path) && { retryOnMount: false, staleTime: Math.max(1000, Number(opts.staleTime ?? Infinity)) };
  const result = useApiQuery<T>(path, { ...opts, ...once });
  useEffect(() => void (shown.current = path));
  const load = async () => {
    const data = await fetchApiQuery<T>(path);
    await needs?.(data);
  };
  if (isScreenShown && result.isPending && shown.current !== path) hold(path, load);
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
  return Promise.all(
    [...prefixes, "/search"].map((prefix) =>
      queryClient.invalidateQueries({
        predicate: (q) => typeof q.queryKey[1] === "string" && (q.queryKey[1] as string).startsWith(prefix),
      })
    )
  ).then(() => undefined);
}
