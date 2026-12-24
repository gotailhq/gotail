// The signed-in account. The session is a cookie of the Go server, and /admin/api/me
// answers with the account and its permissions.

import { createContext, useCallback, useContext, useEffect, useMemo, useRef, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { ApiError, api, setMaxUpload } from "./api";
import { waitForAnswers } from "./opening";
import { queryClient, useApiQuery } from "./query";

export type User = {
  id: number;
  email: string;
  is_superuser: boolean;
  // Group name; empty when the account has no group.
  role?: string;
  first_name?: string;
  last_name?: string;
  // Keys such as "page:create". A superuser has all of them.
  permissions?: string[];
};

type Me = { user: User; site_name: string; has_pages?: boolean; max_upload_size?: number };

// The server writes the site's name into index.html (Go: theShell in web.go), because the
// sign-in screen needs it before /me can answer. Vite's dev server leaves it empty.
function shellSiteName(): string {
  return document.querySelector('meta[name="gotail-site"]')?.getAttribute("content")?.trim() ?? "";
}

type AuthState = { user: User | null; siteName: string; hasPages: boolean; loading: boolean; failure: Error | null };

// refresh asks /me again. Without it RequireAuth would send a user who has just signed in
// back to /login.
type AuthValue = AuthState & { refresh: () => Promise<void> };

const AuthContext = createContext<AuthValue>({ user: null, siteName: "", hasPages: true, loading: true, failure: null, refresh: async () => {} });

export function useAuth() {
  return useContext(AuthContext);
}

// hasPermission only decides what to show; the API is the authority. An empty key is
// refused, even for a superuser.
export function hasPermission(user: User | null, perm: string): boolean {
  if (!user || !perm) return false;
  if (user.is_superuser) return true;
  return (user.permissions ?? []).includes(perm);
}

// useCan allows what needs no permission, and nothing about pages where there are none.
export function useCan(): (perm?: string) => boolean {
  const { user, hasPages } = useAuth();
  return (perm) => !perm || (hasPermission(user, perm) && (hasPages || !perm.startsWith("page:")));
}

export function Allowed({ perm, children }: { perm: string; children: ReactNode }) {
  return useCan()(perm) ? children : null;
}

// PERM holds the permission keys that the admin checks (Go: core/rbac/permissions.go).
export const PERM = {
  // Without adminAccess an account can sign in but not use the admin.
  adminAccess: "admin:access",
  pageView: "page:view",
  pageCreate: "page:create",
  pageEdit: "page:edit",
  pagePublish: "page:publish",
  pageUnpublish: "page:unpublish",
  pageDelete: "page:delete",
  pageMove: "page:move",
  pageApprove: "page:approve",
  pageReject: "page:reject",
  snippetView: "snippet:view",
  snippetCreate: "snippet:create",
  snippetEdit: "snippet:edit",
  snippetDelete: "snippet:delete",
  mediaView: "media:view",
  mediaUpload: "media:upload",
  mediaEdit: "media:edit",
  mediaDelete: "media:delete",
  userView: "user:view",
  userManage: "user:manage",
  settingsView: "settings:view",
  settingsEdit: "settings:edit",
  auditView: "audit:view",
} as const;

export function AuthProvider({ children }: { children: ReactNode }) {
  const me = useApiQuery<Me>("/me", { staleTime: 5 * 60_000 });
  const isShown = useRef(false);
  useEffect(() => void (isShown.current = true), []);
  if (me.isPending && !isShown.current) waitForAnswers(Infinity); // nothing can be drawn without the account

  useEffect(() => setMaxUpload(me.data?.max_upload_size ?? 0), [me.data]);

  const refresh = useCallback(async () => {
    await queryClient.invalidateQueries({ queryKey: ["api", "/me"] });
  }, []);

  const state = useMemo<AuthState>(
    () => ({
      user: me.data?.user ?? null,
      siteName: shellSiteName() || me.data?.site_name || "",
      hasPages: me.data?.has_pages ?? true,
      loading: me.isPending,
      failure: me.error instanceof ApiError && me.error.status === 401 ? null : me.error,
    }),
    [me.data, me.isPending, me.error]
  );

  const value = useMemo<AuthValue>(() => ({ ...state, refresh }), [state, refresh]);
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

// RequireAuth sends visitors without a session to /login, and back here afterwards.
export function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading, failure } = useAuth();
  const loc = useLocation();
  if (loading) return null;
  if (failure) throw failure;
  if (!user) return <Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />;
  return children;
}

// LogoutPage ends the session and loads the admin again, so that nothing of this account
// stays in memory. A link to /logout alone does not sign anybody out.
export function LogoutPage() {
  const asked = useLocation().state === "asked";
  useEffect(() => {
    if (!asked) return;
    void api
      .post("/logout")
      .catch(() => undefined)
      .then(() => window.location.replace("/admin/login"));
  }, [asked]);
  return asked ? null : <Navigate to="/" replace />;
}
