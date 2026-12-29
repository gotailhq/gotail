// The signed-in account. The session is a cookie of the Go server, and /admin/api/me
// answers with the account and its permissions.

import { createContext, useContext, useEffect, useMemo, useRef, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { ApiError, api, onChangedRights, setMaxUpload } from "./api";
import { waitForAnswers } from "./opening";
import { apiKey, queryClient, useApiQuery } from "./query";
import { setZone } from "./zone";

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
  // Such as "Europe/Kyiv"; empty for that of the browser.
  time_zone?: string;
};

type Site = { id: number; name: string };

type Me = { user: User; site_name: string; has_pages?: boolean; sites?: Site[]; max_upload_size?: number; trash_days?: number };

// The server writes the site's name into index.html (Go: internal/spa), because the
// sign-in screen needs it before /me can answer. Vite's dev server leaves it empty.
function shellSiteName(): string {
  return document.querySelector('meta[name="gotail-site"]')?.getAttribute("content")?.trim() ?? "";
}

// sites is empty unless there are several. trashDays is how long deleted things can be restored: 0 without a trash, and
// -1 for no limit.
type Auth = { user: User | null; siteName: string; hasPages: boolean; sites: Site[]; trashDays: number; loading: boolean; failure: Error | null };

const AuthContext = createContext<Auth>({ user: null, siteName: "", hasPages: true, sites: [], trashDays: 0, loading: true, failure: null });

// REMEMBER keeps what was chosen on the sign-in screen, for signing in again.
export const REMEMBER = "gotail.remember";

export async function signIn(email: string, password: string, remember: boolean) {
  const choice = remember ? "1" : ""; // as the API reads a checkbox
  await api.post("/login", { email, password, remember: choice });
  localStorage.setItem(REMEMBER, choice);
}

// askWhoIsIn asks /me again. Without it RequireAuth would send a user who has just signed in back to /login.
export const askWhoIsIn = () => queryClient.invalidateQueries({ queryKey: apiKey("/me") });
onChangedRights(askWhoIsIn);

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
  setZone(me.data?.user.time_zone); // before the screens below are drawn

  const auth = useMemo<Auth>(
    () => ({
      user: me.data?.user ?? null,
      siteName: shellSiteName() || me.data?.site_name || "",
      hasPages: me.data?.has_pages ?? true,
      sites: me.data?.sites ?? [],
      trashDays: me.data?.trash_days ?? 0,
      loading: me.isPending,
      failure: me.error instanceof ApiError && me.error.status === 401 ? null : me.error,
    }),
    [me.data, me.isPending, me.error]
  );

  return <AuthContext.Provider value={auth}>{children}</AuthContext.Provider>;
}

// RequireAuth sends visitors without a session to /login, and back here afterwards.
export function RequireAuth({ children }: { children: ReactNode }) {
  const { user, loading, failure } = useAuth();
  const loc = useLocation();
  if (loading) return null;
  if (user) return children; // also when /me fails later on
  if (failure) throw failure;
  return <Navigate to="/login" replace state={{ from: loc.pathname + loc.search }} />;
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
