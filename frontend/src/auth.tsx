// Session state for the SPA. The session is a same-origin cookie managed by
// the Go server; /admin/api/me resolves it on load.

import { createContext, useCallback, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Navigate, useLocation } from "react-router-dom";
import { Spinner } from "@heroui/react";
import { api } from "./api";

export type User = { id: number; email: string; is_superuser: boolean };

type AuthState = { user: User | null; siteName: string; loading: boolean };

// refresh() re-resolves the session so pages can update auth state after
// login — without it, RequireAuth would bounce a freshly logged-in user
// straight back to /login because the mount-time /me call already ran.
type AuthValue = AuthState & { refresh: () => Promise<void> };

const AuthContext = createContext<AuthValue>({ user: null, siteName: "", loading: true, refresh: async () => {} });

export function useAuth() {
  return useContext(AuthContext);
}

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
  if (loading) {
    return (
      <div className="flex h-screen items-center justify-center">
        <Spinner />
      </div>
    );
  }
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
