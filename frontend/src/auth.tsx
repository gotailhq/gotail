// Session state for the SPA. The session is a same-origin cookie managed by
// the Go server; /admin/api/me resolves it on load, together with the
// permissions the account's group grants — the admin hides what it may not
// open instead of failing section by section.
//
// It is a cached query like every other read (see query.tsx), which is what
// makes it cheap: the chrome, the guards and the login screen all ask for the
// same thing, and one request answers them all.

import { createContext, useCallback, useContext, useMemo, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { api } from "./api";
import { queryClient, resetApiCache, useApiQuery } from "./query";

export type User = {
  id: number;
  email: string;
  is_superuser: boolean;
  // Group name; empty when the account has no group.
  role?: string;
  // The account's name, shown above the address in the sidebar footer; empty
  // for accounts created without one.
  first_name?: string;
  last_name?: string;
  // Every permission the account holds ("page:create", …). A superuser holds
  // all of them.
  permissions?: string[];
};

type Me = { user: User; site_name: string };

// The site's name also travels in the shell the server sent (a meta tag, filled
// in by theShell in web.go). The sign-in screen is why: it names the site before
// anyone has a session, which is exactly when /me cannot answer. /me stays the
// fallback for the one case the shell cannot cover — the Vite dev server, where
// that meta is empty.
function shellSiteName(): string {
  return document.querySelector('meta[name="gotail-site"]')?.getAttribute("content")?.trim() ?? "";
}

type AuthState = { user: User | null; siteName: string; loading: boolean };

// refresh() re-resolves the session so pages can update auth state after
// login — without it, RequireAuth would bounce a freshly logged-in user
// straight back to /login because the mount-time /me call already ran.
type AuthValue = AuthState & { refresh: () => Promise<void> };

const AuthContext = createContext<AuthValue>({ user: null, siteName: "", loading: true, refresh: async () => {} });

export function useAuth() {
  return useContext(AuthContext);
}

// hasPermission reports whether the signed-in account holds a permission. It is
// the SPA-side mirror of the API's requirePerm middleware: the API is the
// authority, this only decides what to show.
//
// An empty key is no access, which is what the API answers too (a blank key
// grants nothing there). Without this the superuser check below would grant
// anything at all — including a key that does not exist — and a screen using ""
// to mean "not applicable" would show the control to exactly the people it
// meant to hide it from.
export function hasPermission(user: User | null, perm: string): boolean {
  if (!user || !perm) return false;
  if (user.is_superuser) return true;
  return (user.permissions ?? []).includes(perm);
}

// Permission keys the admin itself navigates by (Go: core/rbac/permissions.go).
// The sidebar entries and the route guards both read them from here, so a
// section is hidden and refused by the same key. A project's own permission,
// registered in its Go code, is enforced with rbac.PermX on its own routes; the
// admin has no screen for it, so it needs no entry here.
export const PERM = {
  // adminAccess gates the admin itself: every /admin route requires it, so a
  // group that does not have it may sign in but not use the admin (see
  // RequireAdminAccess in guard.tsx).
  adminAccess: "admin:access",
  pageView: "page:view",
  // The bulk actions the pages list offers, one key per thing it may do to
  // several pages: the toolbar shows only what the group holds.
  pagePublish: "page:publish",
  pageUnpublish: "page:unpublish",
  pageDelete: "page:delete",
  pageMove: "page:move",
  snippetView: "snippet:view",
  mediaView: "media:view",
  userManage: "user:manage",
  settingsView: "settings:view",
  auditView: "audit:view",
} as const;

export function AuthProvider({ children }: { children: ReactNode }) {
  // No retry and a long staleTime: a 401 is the login screen rather than a
  // hiccup, and the session only changes when the SPA itself changes it
  // (sign-in, sign-out), both of which invalidate this query.
  const me = useApiQuery<Me>("/me", { retry: false, staleTime: 5 * 60_000 });

  const refresh = useCallback(async () => {
    await queryClient.invalidateQueries({ queryKey: ["api", "/me"] });
  }, []);

  // An error is "not signed in", which is what RequireAuth turns into the login
  // screen; until the first answer arrives nothing is painted (loading).
  const state = useMemo<AuthState>(
    () => ({
      user: me.data?.user ?? null,
      siteName: shellSiteName() || me.data?.site_name || "",
      loading: me.isPending,
    }),
    [me.data, me.isPending]
  );

  const value = useMemo<AuthValue>(() => ({ ...state, refresh }), [state, refresh]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

// RequireAuth redirects unauthenticated visitors to /login, remembering where
// they were headed.
export function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading } = useAuth();
  const loc = useLocation();
  // Nothing is painted until the session is known: the admin appears as soon as
  // the API answers, with no placeholder in between.
  if (loading) return null;
  if (!user) return <Navigate to="/login" replace state={{ from: loc.pathname }} />;
  return children;
}

export async function logout() {
  try {
    await api.post<void>("/logout", undefined);
  } catch {
    // ignore — the client navigates to /login regardless
  }
  // Signing out forgets every cached screen: the next account must not be shown
  // what this one had open.
  resetApiCache();
}
