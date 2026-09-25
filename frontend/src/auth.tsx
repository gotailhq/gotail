// Session state for the SPA. The session is a same-origin cookie managed by
// the Go server; /admin/api/me resolves it on load, together with the
// permissions the account's group grants — the admin hides what it may not
// open instead of failing section by section.

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { api } from "./api";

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
export function hasPermission(user: User | null, perm: string): boolean {
  if (!user) return false;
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
  snippetView: "snippet:view",
  mediaView: "media:view",
  userManage: "user:manage",
  settingsView: "settings:view",
  auditView: "audit:view",
} as const;

export function AuthProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<AuthState>({ user: null, siteName: "", loading: true });

  const refresh = useCallback(async () => {
    try {
      const d = await api.get<{ user: User; site_name: string }>("/me");
      setState({ user: d.user, siteName: d.site_name, loading: false });
    } catch {
      setState({ user: null, siteName: "", loading: false });
    }
  }, []);

  useEffect(() => {
    void refresh();
  }, [refresh]);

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
}
